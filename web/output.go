package web

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/internal/input"
)

const (
	unknownContent = "application/octet-stream"
	linesContent   = "application/jsonl"
	gzipMin        = 1 << 10
	privateContent = "private, no-cache"
)

// Response is an output with headers, cookies or a status. A handler that needs none of them returns the body type.
type Response[T any] struct {
	Body    T
	Header  http.Header
	Cookies []*http.Cookie
	Status  int
}

type response interface {
	parts() (body any, header http.Header, cookies []*http.Cookie, status int)
	body() reflect.Type
}

func (r Response[T]) parts() (any, http.Header, []*http.Cookie, int) {
	return r.Body, r.Header, r.Cookies, r.Status
}
func (Response[T]) body() reflect.Type { return reflect.TypeFor[T]() }

// File is an output with content. It supports Range requests. No script in it runs, also when a user uploaded it.
type File struct {
	Name string
	// Type is the content type. The default comes from the Name.
	Type string
	// Modified lets a client keep the file, and continue a download only if the file is the same.
	Modified time.Time
	Content  io.ReadSeekCloser
	// Download makes the browser save the file, and not show it.
	Download bool
}

// Stream is an output that a function writes, such as an archive. An error after the first byte ends the connection.
type Stream struct {
	Name string
	// Size is the exact number of bytes, so that a browser shows the progress. 0 is not known.
	Size  int64
	Write func(w io.Writer) error
}

// Lines is an output of JSON lines: one T in each line. gusset sends them after Write returns, so an error becomes a normal
// error, and a slow client does not hold a transaction.
type Lines[T any] struct {
	Write func(add func(line T) error) error
}

type lines interface {
	content() ([]byte, error)
	line() reflect.Type
}

func (l Lines[T]) content() ([]byte, error) {
	var all bytes.Buffer
	err := l.Write(func(line T) error {
		if err := json.MarshalWrite(&all, line); err != nil {
			return err
		}
		return all.WriteByte('\n')
	})
	return all.Bytes(), err
}

func (Lines[T]) line() reflect.Type { return reflect.TypeFor[T]() }

// Bytes is content from memory.
func Bytes[T string | []byte](content T) io.ReadSeekCloser {
	return nopCloser{bytes.NewReader([]byte(content))}
}

type nopCloser struct{ io.ReadSeeker }

func (nopCloser) Close() error { return nil }

type bodyKind int

const (
	noBody bodyKind = iota
	jsonBody
	fileBody
	streamBody
)

// body is what an output type sends.
type body struct {
	kind    bodyKind
	json    reflect.Type // of a jsonBody, or of one line
	content string
}

func bodyOf(out reflect.Type) body {
	if r, ok := reflect.TypeAssert[response](reflect.Zero(out)); ok {
		out = r.body()
	}
	switch out {
	case reflect.TypeFor[gusset.None]():
		return body{kind: noBody}
	case reflect.TypeFor[File]():
		return body{kind: fileBody, content: unknownContent}
	case reflect.TypeFor[Stream]():
		return body{kind: streamBody, content: unknownContent}
	}
	if l, ok := reflect.TypeAssert[lines](reflect.Zero(out)); ok {
		return body{kind: jsonBody, json: l.line(), content: linesContent}
	}
	return body{kind: jsonBody, json: out, content: input.JSON}
}

// send writes the output of a handler. statuses are the ones in the OpenAPI document, and the first is the default.
func send(w http.ResponseWriter, r *http.Request, statuses []int, out any) error {
	status := statuses[0]
	var extra http.Header
	var cookies []*http.Cookie
	if full, ok := out.(response); ok {
		var selected int
		out, extra, cookies, selected = full.parts()
		if selected != 0 && !slices.Contains(statuses, selected) {
			return fmt.Errorf("status %d is not in the web.Route of this route", selected)
		} else if selected != 0 {
			status = selected
		}
	}
	kind, content, err := text(out)
	if err != nil {
		return err
	}
	for _, cookie := range cookies {
		setCookie(w, r, cookie)
	}
	switch v := out.(type) {
	case gusset.None:
		setHeaders(w, extra)
		w.WriteHeader(status)
		return nil
	case File:
		return sendFile(w, r, status, v, extra)
	case Stream:
		return sendStream(w, r, status, v, extra)
	}
	sendText(w, r, status, kind, content, extra)
	return nil
}

// text is the complete content of JSON and JSON lines, and nothing for the other outputs.
func text(out any) (kind string, content []byte, err error) {
	switch v := out.(type) {
	case gusset.None, File, Stream:
		return "", nil, nil
	case lines:
		content, err = v.content()
		return linesContent, content, err
	}
	content, err = json.Marshal(out)
	return input.JSON, content, err
}

func setHeaders(w http.ResponseWriter, extra http.Header) {
	for name, values := range extra {
		w.Header()[http.CanonicalHeaderKey(name)] = values
	}
}

func sendFile(w http.ResponseWriter, r *http.Request, status int, f File, extra http.Header) error {
	if f.Content == nil {
		return fmt.Errorf("the web.File %q has no Content", f.Name)
	}
	defer f.Content.Close()
	describeFile(w.Header(), f.Name, f.Type, f.Download)
	if !f.Modified.IsZero() {
		size, err := f.Content.Seek(0, io.SeekEnd) // ServeContent goes back to the start
		if err != nil {
			return err
		}
		w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, f.Modified.UnixNano(), size))
	}
	setHeaders(w, extra)
	if status != http.StatusOK {
		w = &withStatus{w, status}
	}
	http.ServeContent(w, r, f.Name, f.Modified, f.Content)
	return nil
}

// withStatus replaces the status 200 of http.ServeContent. A part of a file and an unchanged file keep their own.
type withStatus struct {
	http.ResponseWriter
	status int
}

func (w *withStatus) WriteHeader(status int) {
	if status == http.StatusOK {
		status = w.status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *withStatus) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func sendStream(w http.ResponseWriter, r *http.Request, status int, s Stream, extra http.Header) error {
	describeFile(w.Header(), s.Name, "", true)
	w.Header().Set("X-Accel-Buffering", "no") // nginx writes the complete stream to its disk without this
	if s.Size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(s.Size, 10))
	}
	setHeaders(w, extra)
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return nil
	}
	sent := &counter{Writer: w}
	err := s.Write(sent)
	if err == nil && s.Size > 0 && sent.bytes != s.Size {
		err = fmt.Errorf("Write sent %d bytes, and Size is %d", sent.bytes, s.Size)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "stream failed", routeAttr(r), "error", err)
		panic(http.ErrAbortHandler) // the client then knows that the content is not complete
	}
	return nil
}

type counter struct {
	io.Writer
	bytes int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.Writer.Write(p)
	c.bytes += int64(n)
	return n, err
}

func sendText(w http.ResponseWriter, r *http.Request, status int, kind string, content []byte, extra http.Header) {
	header := w.Header()
	header.Set("Content-Type", kind)
	if len(content) >= gzipMin {
		header.Add("Vary", "Accept-Encoding")
		if accepted(r.Header.Values("Accept-Encoding"), "gzip") != "" {
			header.Set("Content-Encoding", "gzip")
			content = compress(content)
		}
	}
	setHeaders(w, extra)
	w.WriteHeader(status)
	_, _ = w.Write(content)
}

func compress(content []byte) []byte {
	var small bytes.Buffer
	zip, _ := gzip.NewWriterLevel(&small, gzip.BestSpeed)
	_, _ = zip.Write(content) // a buffer has no error
	_ = zip.Close()
	return small.Bytes()
}

func describeFile(h http.Header, name, kind string, download bool) {
	h.Set("Cache-Control", privateContent)
	h.Set("Content-Type", cmp.Or(kind, mime.TypeByExtension(path.Ext(name)), unknownContent))
	if download {
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
}
