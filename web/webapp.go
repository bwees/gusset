package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	indexPage = "index.html"
	immutable = "/immutable/" // SvelteKit puts files with a hash in their name there
)

var precompressed = []struct{ encoding, suffix string }{{"br", ".br"}, {"gzip", ".gz"}}

// webApp serves the files of a single page application. A page that is not a file gets index.html.
type webApp struct {
	files fs.FS
	tags  map[string]string
}

func newWebApp(files fs.FS) (*webApp, error) {
	a := &webApp{files: files, tags: map[string]string{}}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := fs.ReadFile(files, name)
		sum := sha256.Sum256(content)
		a.tags[name] = `"` + base64.RawURLEncoding.EncodeToString(sum[:12]) + `"`
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("the web application: %w", err)
	}
	if a.tags[indexPage] == "" {
		return nil, errors.New("the web application has no index.html. Build it before the server")
	}
	return a, nil
}

func (a *webApp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		fail(w, r, errMethod)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if a.tags[name] == "" {
		if !strings.Contains(r.Header.Get("Accept"), "text/html") {
			fail(w, r, errNoRoute.with("there is no file %s", r.URL.Path))
			return
		}
		name = indexPage
	}
	h, sent := w.Header(), name
	h.Set("Cache-Control", "no-cache")
	if strings.Contains(name, immutable) {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	if kind := mime.TypeByExtension(path.Ext(name)); kind != "" {
		h.Set("Content-Type", kind)
	}
	h.Set("Vary", "Accept-Encoding, Accept")
	for _, p := range precompressed {
		if strings.Contains(r.Header.Get("Accept-Encoding"), p.encoding) && a.tags[name+p.suffix] != "" {
			sent = name + p.suffix
			h.Set("Content-Encoding", p.encoding)
			break
		}
	}
	h.Set("ETag", a.tags[sent])
	content, err := fs.ReadFile(a.files, sent)
	if err != nil {
		fail(w, r, err)
		return
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(content))
}
