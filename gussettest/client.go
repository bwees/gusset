package gussettest

import (
	"bytes"
	"encoding/binary"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bwees/gusset/internal/input"
	"github.com/bwees/gusset/internal/testlog"
	"github.com/bwees/gusset/web"
)

const (
	host      = "app.test"
	apiPrefix = "/api"
)

var (
	firstAddress = netip.MustParseAddr("198.18.0.0") // the range for tests, RFC 2544
	clients      atomic.Uint32
)

// Client is one browser or one program. It calls the routes without a network, keeps cookies, and has its own address.
type Client struct {
	t       testing.TB
	handler http.Handler
	header  http.Header
	jar     http.CookieJar
	address string
	prefix  string
}

func newClient(t testing.TB, handler http.Handler) *Client {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &Client{t: t, handler: handler, header: http.Header{}, jar: jar, address: nextAddress(), prefix: apiPrefix}
}

func nextAddress() string {
	a := firstAddress.As4()
	binary.BigEndian.PutUint32(a[:], binary.BigEndian.Uint32(a[:])+clients.Add(1))
	return netip.AddrPortFrom(netip.AddrFrom4(a), 1).String()
}

// With is a new client that sends one more header with each request. It has no cookies.
func (c *Client) With(name, value string) *Client {
	out := newClient(c.t, c.handler)
	out.header, out.address, out.prefix = c.header.Clone(), c.address, c.prefix
	out.header.Set(name, value)
	return out
}

// Root is the same client for complete paths, without /api. Use it for a route with Root.
func (c *Client) Root() *Client {
	out := *c
	out.prefix = ""
	return &out
}

func (c *Client) Get[Out any](path string, in any) Out {
	c.t.Helper()
	return c.call[Out](http.MethodGet, path, in)
}

func (c *Client) Post[Out any](path string, in any) Out {
	c.t.Helper()
	return c.call[Out](http.MethodPost, path, in)
}

func (c *Client) Put[Out any](path string, in any) Out {
	c.t.Helper()
	return c.call[Out](http.MethodPut, path, in)
}

func (c *Client) Patch[Out any](path string, in any) Out {
	c.t.Helper()
	return c.call[Out](http.MethodPatch, path, in)
}

func (c *Client) Delete[Out any](path string, in any) Out {
	c.t.Helper()
	return c.call[Out](http.MethodDelete, path, in)
}

func (c *Client) call[Out any](method, path string, in any) (out Out) {
	c.t.Helper()
	w, log := c.do(method, path, in)
	if w.Code >= http.StatusBadRequest {
		c.t.Fatalf("%s %s answers %s", method, path, describe(w, log))
	}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			c.t.Fatalf("%s %s: the answer is not a %T: %v", method, path, out, err)
		}
	}
	return out
}

// Fails sends a request that the server must refuse with this code. It returns the error.
func (c *Client) Fails(code, method, path string, in any) web.Problem {
	c.t.Helper()
	w, log := c.do(method, path, in)
	p := problemOf(w)
	if p.Code != code {
		c.t.Fatalf("%s %s answers %s\nwant the code %q", method, path, describe(w, log), code)
	}
	return p
}

// Do returns the complete answer, for example to look at a header or a file.
func (c *Client) Do(method, path string, in any) *httptest.ResponseRecorder {
	c.t.Helper()
	w, _ := c.do(method, path, in)
	return w
}

func (c *Client) do(method, path string, in any) (*httptest.ResponseRecorder, string) {
	c.t.Helper()
	if in == nil {
		in = struct{}{}
	}
	var log bytes.Buffer
	r, err := input.NewRequest(testlog.With(c.t.Context(), &log), method, c.prefix+path, in)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	if _, field, missing := strings.Cut(r.URL.Path, "{"); missing {
		field, _, _ = strings.Cut(field, "}")
		c.t.Fatalf("%s %s: %T has no field with the tag path:%q", method, path, in, field)
	}
	w := c.Send(r)
	_, _ = c.t.Output().Write(log.Bytes())
	return w, log.String()
}

// Send sends a request of your own, with the headers and the cookies of this client. Its path is complete, such as
// /api/uploads/7. Use it for a route from Router.Handle.
func (c *Client) Send(r *http.Request) *httptest.ResponseRecorder {
	r.RemoteAddr = c.address
	for name, values := range c.headers(r.URL.Path) {
		r.Header[name] = append(r.Header[name], values...)
	}
	w := httptest.NewRecorder()
	if r.Body == nil {
		r.Body = http.NoBody // as a real server does
	}
	c.handler.ServeHTTP(w, r)
	c.jar.SetCookies(site(r.URL.Path), w.Result().Cookies())
	return w
}

func site(path string) *url.URL { return &url.URL{Scheme: "http", Host: host, Path: path} }

func (c *Client) headers(path string) http.Header {
	out := c.header.Clone()
	for _, cookie := range c.jar.Cookies(site(path)) {
		out.Add("Cookie", cookie.Name+"="+cookie.Value)
	}
	return out
}

func problemOf(w *httptest.ResponseRecorder) (p web.Problem) {
	if strings.HasPrefix(w.Header().Get("Content-Type"), "application/problem+json") {
		_ = json.Unmarshal(w.Body.Bytes(), &p)
	}
	return p
}

func describe(w *httptest.ResponseRecorder, log string) string {
	p := problemOf(w)
	if p.Code == "" {
		return fmt.Sprintf("%d %s", w.Code, w.Body)
	}
	text := fmt.Sprintf("%d %s: %s", w.Code, p.Code, p.Detail)
	for _, f := range p.Errors {
		text += fmt.Sprintf("\n  %s: %s", f.Field, f.Message)
	}
	if w.Code == http.StatusInternalServerError {
		text += "\n" + strings.TrimSpace(log)
	}
	return text
}
