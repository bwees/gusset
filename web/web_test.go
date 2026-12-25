package web_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/broadcast"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/patch"
	"github.com/bwees/gusset/river"
	"github.com/bwees/gusset/web"

	_ "github.com/jackc/pgx/v5/stdlib"
)

type Role string

const (
	Viewer Role = "viewer"
	Editor Role = "editor"
)

func (Role) Values() []Role { return []Role{Viewer, Editor} }

type person struct {
	Name string
	Only string // the one permission, or all when empty
}

func (p person) Can(permission string) bool { return p.Only == "" || p.Only == permission }

// people signs in with "Authorization: <name>[ <permission>]".
type people struct{}

func (people) RegisterInputs(in *web.Inputs) {
	in.SignIn(func(_ context.Context, r *http.Request) (person, error) {
		name, only, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		switch name {
		case "":
			return person{}, apperr.Unauthorized("sign in first")
		case "broken":
			return person{}, errors.New("database password is hunter2")
		}
		return person{Name: name, Only: only}, nil
	}, web.Bearer)
}

type routes func(r *web.Router)

func (f routes) RegisterRoutes(r *web.Router) { f(r) }

func serve(t *testing.T, c web.Config, register routes) http.Handler {
	t.Helper()
	server, err := newServer(c, &clock.Clock{}, people{}, register)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Stop(context.Background()) })
	return server
}

type server interface {
	http.Handler
	app.Part
}

// newServer builds the web server of an application that has these components.
func newServer(c web.Config, now *clock.Clock, components ...any) (server, error) {
	spec := gusset.App{Modules: []gusset.Module{web.Module(c)}}.Spec(nothing{}, now, process.Info{WebAddress: "127.0.0.1:0"})
	spec.Values = append(spec.Values, components...)
	a, err := app.New(spec)
	if err != nil {
		return nil, err
	}
	found, _ := app.Find[server](a)
	return found, nil
}

type result struct {
	*httptest.ResponseRecorder
	Problem web.Problem
}

func (r result) fields() string {
	var out []string
	for _, f := range r.Problem.Errors {
		out = append(out, f.Field+" "+f.Message)
	}
	slices.Sort(out)
	return strings.Join(out, "; ")
}

func call(h http.Handler, method, path, body string, header ...string) result {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	out := result{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(out, r)
	if out.Code >= http.StatusBadRequest {
		_ = json.Unmarshal(out.Body.Bytes(), &out.Problem)
	}
	return out
}

type nothing struct{}

func ok(context.Context, nothing) (struct{}, error) { return struct{}{}, nil }

func TestTheRuleIsCheckedBeforeTheBody(t *testing.T) {
	type in struct {
		User person
		Name string `json:"name"`
	}
	s := serve(t, web.Config{}, func(r *web.Router) {
		h := func(_ context.Context, in in) (string, error) { return in.User.Name, nil }
		r.Post("/needs", h, web.Route{Access: web.Needs(Editor), ID: "needs"})
		r.Post("/signed-in", h, web.Route{Access: web.SignedIn(), ID: "signedIn"})
	})
	for _, test := range []struct {
		path, authorization string
		status              int
		code                string
	}{
		{"/needs", "", 401, "unauthorized"},
		{"/needs", "ann viewer", 403, "permission_missing"},
		{"/needs", "ann editor", 400, "invalid_json"},
		{"/needs", "ann", 400, "invalid_json"},
		{"/needs", "broken", 500, "internal"},
		{"/signed-in", "", 401, "unauthorized"},
		{"/signed-in", "ann editor", 400, "invalid_json"},
	} {
		got := call(s, "POST", "/api"+test.path, "{", "Authorization", test.authorization)
		if got.Code != test.status || got.Problem.Code != test.code {
			t.Errorf("%s as %q: %d %s", test.path, test.authorization, got.Code, got.Body)
		}
	}
	if got := call(s, "POST", "/api/needs", `{"name":"x"}`, "Authorization", "ann editor"); got.Body.String() != `"ann"` {
		t.Error(got.Body)
	}
}

func TestAPublicRouteCanHaveAUser(t *testing.T) {
	type in struct{ User *person }
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Get("/", func(_ context.Context, in in) (bool, error) { return in.User != nil, nil }, web.Route{Access: web.Public(), ID: "x"})
	})
	for authorization, want := range map[string]string{"": "false", "ann": "true"} {
		if got := call(s, "GET", "/api/", "", "Authorization", authorization); got.Body.String() != want {
			t.Errorf("%q: %s", authorization, got.Body)
		}
	}
}

type paging struct {
	Limit int `query:"limit" default:"100" minimum:"1" maximum:"1000"`
}

type everything struct {
	paging
	ID          int                 `path:"id"`
	IDs         []int               `query:"ids"`
	Role        Role                `query:"role"`
	After       time.Time           `query:"after"`
	Theme       string              `cookie:"theme"`
	Language    string              `header:"Accept-Language" required:"true"`
	Name        string              `json:"name" minLength:"2"`
	Password    string              `json:"password" minLength:"8"`
	Size        int                 `json:"size" default:"7"`
	Nick        *string             `json:"nick,omitzero"`
	Cover       *string             `json:"cover"`
	Description patch.Field[string] `json:"description,omitzero"`
	Members     []struct {
		Role Role `json:"role"`
	} `json:"members,omitzero"`
}

func (e everything) Validate() error {
	if e.Name == e.Password {
		return apperr.InvalidField("password", "must not be the name")
	}
	return nil
}

func TestInput(t *testing.T) {
	var got everything
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Patch("/things/{id}", func(_ context.Context, in everything) (struct{}, error) { got = in; return struct{}{}, nil }, web.Route{Access: web.Public(), ID: "x"})
	})
	send := func(path, body string) result {
		t.Helper()
		return call(s, "PATCH", "/api/things/"+path, body, "Accept-Language", "de", "Cookie", "theme=dark")
	}
	valid := `{"name":"ann","password":"12345678","cover":null`

	if res := send("5?ids=1&ids=2&role=editor&after=2026-01-02T03:04:05Z&utm=x", valid+`}`); res.Code != 204 {
		t.Fatal(res.Body)
	}
	if got.ID != 5 || !slices.Equal(got.IDs, []int{1, 2}) || got.Role != Editor || got.After.Year() != 2026 || got.Theme != "dark" || got.Language != "de" || got.Limit != 100 || got.Size != 7 || got.Description.Set {
		t.Errorf("%+v", got)
	}
	send("5", valid+`,"description":null}`)
	if !got.Description.Set || got.Description.Value != nil {
		t.Errorf("null: %+v", got.Description)
	}
	send("5", valid+`,"description":"x"}`)
	if got.Description.Value == nil || *got.Description.Value != "x" {
		t.Errorf("value: %+v", got.Description)
	}

	for _, test := range []struct{ path, body, want string }{
		{"x?limit=0&role=boss", valid + `}`, "id has a wrong value; limit must be at least 1; role must be one of viewer, editor"},
		{"5", `{"name":"a","password":"short","nick":null,"NAME":"x"}`, "NAME is not a known field; cover is required; name must have at least 2 characters; nick must not be null; password must have at least 8 characters"},
		{"5", valid + `,"members":[{"role":"viewer"},{"role":"boss"}]}`, `members[1].role must be one of viewer, editor`},
		{"5", `{"name":"12345678","password":"12345678","cover":null}`, "password must not be the name"},
	} {
		res := send(test.path, test.body)
		if res.Code != 422 || res.fields() != test.want {
			t.Errorf("%s:\ngot  %d %s\nwant %s", test.body, res.Code, res.fields(), test.want)
		}
		if strings.Contains(res.Body.String(), `short"`) {
			t.Error("the answer has the password")
		}
	}
}

func TestUpload(t *testing.T) {
	const limit = 1 << 20
	type in struct {
		User    person
		Name    string    `query:"name"`
		Content io.Reader `body:"image/*"`
	}
	started := make(chan bool, 1)
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Post("/assets", func(_ context.Context, in in) (string, error) {
			first := make([]byte, 1)
			if _, err := io.ReadFull(in.Content, first); err != nil {
				return "", err
			}
			started <- true
			n, err := io.Copy(io.Discard, in.Content)
			return fmt.Sprint(in.Name, n+1), err
		}, web.Route{Access: web.SignedIn(), ID: "upload", MaxBody: limit})
	})
	if got := call(s, "POST", "/api/assets", "x"); got.Code != 401 {
		t.Error(got.Code)
	}
	if got := call(s, "POST", "/api/assets", "x", "Authorization", "ann"); got.Problem.Code != "unsupported_media_type" {
		t.Error(got.Body)
	}
	if got := call(s, "POST", "/api/assets", strings.Repeat("x", limit+1), "Authorization", "ann", "Content-Type", "image/png"); got.Code != 413 || got.Problem.Code != "body_too_large" {
		t.Error(got.Body)
	}
	<-started

	content, writer := io.Pipe()
	r := httptest.NewRequest(http.MethodPost, "/api/assets?name=a", content)
	r.Header.Set("Authorization", "ann")
	r.Header.Set("Content-Type", "image/jpeg")
	w := httptest.NewRecorder()
	go func() {
		_, _ = writer.Write([]byte("abc"))
		<-started // the handler runs before the upload is complete
		_, _ = writer.Write([]byte("def"))
		_ = writer.Close()
	}()
	s.ServeHTTP(w, r)
	if w.Body.String() != `"a6"` {
		t.Error(w.Body)
	}
}

func TestOutput(t *testing.T) {
	streams := 0
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Post("/created", func(context.Context, nothing) ([]string, error) { return nil, nil }, web.Route{Access: web.Public(), ID: "created"})
		r.Post("/empty", ok, web.Route{Access: web.Public(), ID: "empty"})
		r.Post("/duplicate", func(context.Context, nothing) (web.Response[string], error) {
			return web.Response[string]{Body: "x", Status: 200, Cookies: []*http.Cookie{{Name: "a", Value: "b"}}}, nil
		}, web.Route{Access: web.Public(), ID: "duplicate", Also: []int{200}})
		r.Post("/undeclared", func(context.Context, nothing) (web.Response[string], error) {
			return web.Response[string]{Status: 202}, nil
		}, web.Route{Access: web.Public(), ID: "undeclared"})
		r.Get("/file", func(context.Context, nothing) (web.File, error) {
			return web.File{Name: "Käse.txt", Content: web.Bytes("0123456789"), Download: true}, nil
		}, web.Route{Access: web.Public(), ID: "file"})
		r.Post("/report", func(context.Context, nothing) (web.File, error) {
			return web.File{Name: "a.txt", Content: web.Bytes("0123456789")}, nil
		}, web.Route{Access: web.Public(), ID: "report"})
		r.Get("/long", func(context.Context, nothing) (string, error) { return strings.Repeat("a", 2000), nil }, web.Route{Access: web.Public(), ID: "long"})
		r.Get("/stream", func(context.Context, nothing) (web.Stream, error) {
			return web.Stream{Name: "a.zip", Write: func(w io.Writer) error { streams++; _, err := io.WriteString(w, "zip"); return err }}, nil
		}, web.Route{Access: web.Public(), ID: "stream"})
	})
	check := func(got result, status int, body, header, value string) {
		t.Helper()
		if got.Code != status || got.Body.String() != body || header != "" && got.Header().Get(header) != value {
			t.Errorf("%d %q %s=%q", got.Code, got.Body, header, got.Header().Get(header))
		}
	}
	check(call(s, "POST", "/api/created", ""), 201, "[]", "Cache-Control", "no-store")
	check(call(s, "POST", "/api/empty", ""), 204, "", "", "")
	check(call(s, "POST", "/api/duplicate", ""), 200, `"x"`, "Set-Cookie", "a=b")
	if got := call(s, "POST", "/api/undeclared", ""); got.Code != 500 {
		t.Error(got.Code)
	}
	check(call(s, "GET", "/api/file", "", "Range", "bytes=2-4"), 206, "234", "Content-Disposition", "attachment; filename*=utf-8''K%C3%A4se.txt")
	check(call(s, "GET", "/api/stream", ""), 200, "zip", "Content-Type", "application/zip")
	long := call(s, "GET", "/api/long", "", "Accept-Encoding", "gzip")
	zip, err := gzip.NewReader(long.Body)
	if err != nil {
		t.Fatal(err)
	}
	if content, _ := io.ReadAll(zip); len(content) != 2002 {
		t.Error(len(content))
	}
	if got := call(s, "GET", "/api/long", "", "Accept-Encoding", "gzip;q=0"); got.Body.Len() != 2002 {
		t.Error("the client refuses gzip")
	}
	check(call(s, "POST", "/api/report", ""), 201, "0123456789", "Content-Type", "text/plain; charset=utf-8")
	check(call(s, "POST", "/api/report", "", "Range", "bytes=2-4"), 206, "234", "", "")
	streams = 0
	check(call(s, "HEAD", "/api/stream", ""), 200, "", "Content-Type", "application/zip")
	if streams != 0 {
		t.Error("HEAD writes the stream")
	}
}

type byToken struct {
	Token string `path:"token"`
}

func TestAShortAddress(t *testing.T) {
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Get("/s/{token}", func(_ context.Context, in byToken) (web.File, error) {
			if in.Token != "abc" {
				return web.File{}, apperr.Gone("this link has expired")
			}
			return web.File{Name: "plan.html", Content: web.Bytes("<script>"), Modified: time.Unix(1, 5)}, nil
		}, web.Route{Access: web.Public(), Root: true, ID: "shared"})
	})
	got := call(s, "GET", "/s/abc", "")
	policy, tag := got.Header().Get("Content-Security-Policy"), got.Header().Get("ETag")
	if got.Code != 200 || got.Body.String() != "<script>" || !strings.Contains(policy, "sandbox") || !strings.Contains(policy, "default-src 'none'") {
		t.Errorf("%d %s %v", got.Code, got.Body, got.Header())
	}
	if got := call(s, "GET", "/s/abc", "", "If-None-Match", tag); got.Code != 304 {
		t.Errorf("%d for the ETag %s", got.Code, tag)
	}
	if got := call(s, "GET", "/s/abc", "", "Range", "bytes=1-", "If-Range", `"an older one"`); got.Code != 200 {
		t.Errorf("%d: a download continues with a different version", got.Code)
	}
	if got := call(s, "GET", "/s/x", ""); got.Problem.Code != "gone" || got.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%d %v", got.Code, got.Header())
	}
	if got := call(s, "GET", "/api/s/abc", ""); got.Code != 404 {
		t.Error("the route also has an address below /api")
	}
	if document := compact(t, call(s, "GET", "/api/openapi.json", "").Body.Bytes()); !strings.Contains(document, `"/s/{token}":{`) {
		t.Error(document)
	}
	for _, own := range []string{"/api", "/livez", "/readyz"} {
		_, err := newServer(web.Config{}, &clock.Clock{}, routes(func(r *web.Router) { r.Get(own+"/x", ok, web.Route{Access: web.Public(), Root: true}) }))
		if want := "GET " + own + "/x: a route with Root cannot begin with " + own; err == nil || err.Error() != want {
			t.Errorf("got %v, want %s", err, want)
		}
	}
}

func TestTheSizeOfAStream(t *testing.T) {
	size := int64(3)
	server := httptest.NewServer(serve(t, web.Config{}, func(r *web.Router) {
		r.Get("/zip", func(context.Context, nothing) (web.Stream, error) {
			return web.Stream{Name: "a.zip", Size: size, Write: func(w io.Writer) error { _, err := io.WriteString(w, "zip"); return err }}, nil
		}, web.Route{Access: web.Public(), ID: "zip"})
	}))
	defer server.Close()
	for announced, complete := range map[int64]bool{3: true, 2: false, 4: false, 0: true} {
		size = announced
		r, err := http.Get(server.URL + "/api/zip")
		if err == nil {
			_, err = io.ReadAll(r.Body)
			r.Body.Close()
		}
		if complete != (err == nil) {
			t.Errorf("Size %d for 3 bytes: %v", announced, err)
		} else if complete && (r.ContentLength != 3 || r.Header.Get("X-Accel-Buffering") != "no") {
			t.Errorf("Size %d: %d %v", announced, r.ContentLength, r.Header)
		}
	}
}

func TestCookies(t *testing.T) {
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Post("/login", func(context.Context, nothing) (web.Response[gusset.None], error) {
			return web.Response[gusset.None]{Cookies: []*http.Cookie{web.NewCookie("session", "a", time.Hour), web.NewCookie("old", "", -1)}}, nil
		}, web.Route{Access: web.Public(), ID: "login"})
	})
	for proto, secure := range map[string]string{"http": "", "https": "; Secure"} {
		r := httptest.NewRequest(http.MethodPost, "/api/login", nil)
		r.RemoteAddr = "127.0.0.1:1"
		r.Header.Set("X-Forwarded-Proto", proto)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		want := []string{"session=a; Path=/; Max-Age=3600; HttpOnly" + secure + "; SameSite=Lax", "old=; Path=/; Max-Age=0; HttpOnly" + secure + "; SameSite=Lax"}
		if got := w.Header()["Set-Cookie"]; !slices.Equal(got, want) {
			t.Errorf("%s: %q", proto, got)
		}
	}
}

func TestToken(t *testing.T) {
	for _, test := range []struct{ cookie, header, want string }{
		{"session=ann", "Bearer proxy", "ann"},
		{"session=", "bearer key", "key"},
		{"", "Bearer key", "key"},
		{"other=x", "Basic key", ""},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Cookie", test.cookie)
		r.Header.Set("Authorization", test.header)
		if got := web.Token(r, "session"); got != test.want {
			t.Errorf("%q, %q: %q, want %q", test.cookie, test.header, got, test.want)
		}
	}
}

func TestErrors(t *testing.T) {
	logs := captureLogs(t, slog.LevelInfo)
	full := apperr.New(apperr.KindConflict, "album_full", "the album is full")
	s := serve(t, web.Config{}, func(r *web.Router) {
		for path, h := range map[string]func(ctx context.Context) error{
			"own":      func(context.Context) error { return fmt.Errorf("internal words: %w", full.With("%d photos", 9)) },
			"internal": func(context.Context) error { return errors.New("secret table") },
			"panic":    func(context.Context) error { panic("secret panic") },
			"slow":     func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
			"retry": func(context.Context) error {
				return &apperr.Error{Kind: apperr.KindTooManyRequests, RetryAfter: time.Minute}
			},
		} {
			r.Get("/"+path, func(ctx context.Context, _ nothing) (string, error) { return "", h(ctx) }, web.Route{Access: web.Public(), ID: path, Timeout: 10 * time.Millisecond})
		}
	})
	for path, want := range map[string]string{
		"own":      `{"status":409,"title":"Conflict","code":"album_full","detail":"9 photos","requestId":"ID"}`,
		"internal": `{"status":500,"title":"Internal Server Error","code":"internal","detail":"something went wrong on the server","requestId":"ID"}`,
		"panic":    `{"status":500,"title":"Internal Server Error","code":"internal","detail":"something went wrong on the server","requestId":"ID"}`,
		"slow":     `{"status":503,"title":"Service Unavailable","code":"timeout","detail":"the server needed too much time","requestId":"ID"}`,
		"retry":    `{"status":429,"title":"Too Many Requests","code":"too_many_requests","requestId":"ID"}`,
		"none":     `{"status":404,"title":"Not Found","code":"route_not_found","detail":"there is no route /api/none","requestId":"ID"}`,
	} {
		got := call(s, "GET", "/api/"+path, "")
		if body := strings.Replace(got.Body.String(), got.Header().Get("X-Request-Id"), "ID", 1); body != want {
			t.Errorf("%s: %s", path, body)
		}
	}
	if got := call(s, "POST", "/api/own", ""); got.Code != 405 || got.Header().Get("Allow") != "GET, HEAD" {
		t.Error(got.Code, got.Header())
	}
	if !strings.Contains(logs.String(), "secret table") || !strings.Contains(logs.String(), "web_test.go") {
		t.Error("the log has no error or no stack", logs.String())
	}
	if want := `level=INFO msg="request failed" method=GET route=/api/own error="internal words: 9 photos"`; !strings.Contains(logs.String(), want) || strings.Count(logs.String(), "request failed") != 4 {
		t.Errorf("want this line, and one for each of internal, panic and slow: %s\n%s", want, logs)
	}
	if !errors.Is(full.With("x"), full) || !errors.Is(full, apperr.ErrConflict) || errors.Is(apperr.Conflict("x"), full) {
		t.Error("errors.Is")
	}
}

func TestTrustedProxy(t *testing.T) {
	type in struct{ Client web.Client }
	s := serve(t, web.Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}, func(r *web.Router) {
		r.Get("/", func(_ context.Context, in in) (string, error) {
			return fmt.Sprint(in.Client.Address, " ", in.Client.Secure), nil
		}, web.Route{Access: web.Public(), ID: "x"})
	})
	for _, test := range []struct {
		peer, forwarded, want string
		tls, keepsID          bool
	}{
		{"203.0.113.9:1", "1.1.1.1", `"203.0.113.9 false"`, false, false},
		{"203.0.113.9:1", "", `"203.0.113.9 true"`, true, false},
		{"10.0.0.2:1", "6.6.6.6, 198.51.100.7, 10.0.0.3", `"198.51.100.7 true"`, false, true},
		{"127.0.0.1:1", "198.51.100.7", `"198.51.100.7 true"`, false, true},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/", nil)
		r.RemoteAddr = test.peer
		r.Header.Set("X-Forwarded-For", test.forwarded)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Request-Id", "from-proxy")
		if test.tls {
			r.TLS = &tls.ConnectionState{}
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Body.String() != test.want || (w.Header().Get("X-Request-Id") == "from-proxy") != test.keepsID {
			t.Errorf("%s: %s %s", test.peer, w.Body, w.Header().Get("X-Request-Id"))
		}
	}
}

func TestTheHostOfATrustedProxy(t *testing.T) {
	logs := captureLogs(t, slog.LevelInfo)
	s := serve(t, web.Config{}, func(r *web.Router) { r.Post("/", ok, web.Route{Access: web.Public(), ID: "x"}) })
	send := func(peer string) int {
		r := httptest.NewRequest(http.MethodPost, "http://internal:8080/api/", nil)
		r.RemoteAddr = peer
		r.Header.Set("Origin", "https://todo.example.com")
		r.Header.Set("X-Forwarded-Host", "evil.example, todo.example.com")
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	if trusted, other, again := send("127.0.0.1:1"), send("172.18.0.2:1"), send("172.18.0.2:1"); trusted != 204 || other != 403 || again != 403 {
		t.Error(trusted, other, again)
	}
	const want = "X-Forwarded-Proto from 172.18.0.2 is ignored. If this is your proxy, set WEB_TRUSTED_PROXIES"
	if strings.Count(logs.String(), want) != 1 {
		t.Errorf("want one warning:\n%s", logs)
	}
}

func captureLogs(t *testing.T, level slog.Level) *bytes.Buffer {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &logs
}

func TestNoLogLineHasThePath(t *testing.T) {
	const token = "secret-token"
	logs := captureLogs(t, slog.LevelDebug)
	s := serve(t, web.Config{}, func(r *web.Router) {
		public := web.Route{Access: web.Public(), ID: "a"}
		r.Get("/links/{token}", func(context.Context, byToken) (string, error) { return "", errors.New("no table") }, public)
		public.ID = "b"
		r.Get("/streams/{token}", func(context.Context, byToken) (web.Stream, error) {
			return web.Stream{Write: func(io.Writer) error { return errors.New("no disk") }}, nil
		}, public)
		r.Handle("GET /s/{token}", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("broken") }), web.Route{Access: web.Public()})
	})
	for _, path := range []string{"/api/links/", "/api/streams/", "/s/", "/unknown/"} {
		func() {
			defer func() { _ = recover() }() // a stream that fails ends the connection
			call(s, "GET", path+token, "")
		}()
	}
	for _, want := range []string{
		`level=ERROR msg="request failed" method=GET route=/api/links/{token} error="no table"`,
		`level=ERROR msg="stream failed" route=/api/streams/{token} error="no disk"`,
		`level=ERROR msg="request failed" method=GET route=/s/{token} error="panic: broken`,
		`level=DEBUG msg=request method=GET route=/api/links/{token} status=500`,
		`level=DEBUG msg=request method=GET status=404`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("no line %s", want)
		}
	}
	if strings.Contains(logs.String(), token) {
		t.Errorf("the log has the token:\n%s", logs)
	}
}

func TestAPageOfADifferentSite(t *testing.T) {
	const site, lan, evil = "https://app.example.com", "http://todo.lan:8080", "https://evil.example"
	s := serve(t, web.Config{Origins: []string{"https://App.example.com:443", lan}}, func(r *web.Router) {
		r.Get("/", ok, web.Route{Access: web.SignedIn(), ID: "read"})
		r.Get("/open", ok, web.Route{Access: web.Public(), ID: "open"})
		r.Post("/", ok, web.Route{Access: web.Public(), ID: "write"})
	})
	for origin, code := range map[string]string{evil: "cross_origin", "http://app.example.com": "cross_origin", site: "", lan: "", "http://example.com": "", "": ""} {
		got := call(s, "POST", "/api/", "", "Origin", origin)
		listed := origin == site || origin == lan
		if socket := call(s, "GET", "/api/open", "", "Origin", origin, "Upgrade", "websocket"); socket.Problem.Code != code {
			t.Errorf("a WebSocket from %q: %d %s", origin, socket.Code, socket.Body)
		}
		if got.Problem.Code != code || listed != (got.Header().Get("Access-Control-Allow-Origin") == origin && origin != "") {
			t.Errorf("%q: %d %v %s", origin, got.Code, got.Header(), got.Body)
		}
	}
	for origin, permitted := range map[string]bool{site: true, evil: false} {
		got := call(s, "OPTIONS", "/api/", "", "Origin", origin, "Access-Control-Request-Method", "PATCH", "Access-Control-Request-Headers", "authorization,content-type")
		h := got.Header()
		if permitted != (h.Get("Access-Control-Allow-Origin") == origin && h.Get("Access-Control-Allow-Credentials") == "true" &&
			strings.Contains(h.Get("Access-Control-Allow-Methods"), "PATCH") && got.Code < 300) {
			t.Errorf("preflight of %s: %d %v", origin, got.Code, h)
		}
	}
	// The page must be able to read the reason and the request ID of a refused request.
	refused := call(s, "GET", "/api/", "", "Origin", site)
	if h := refused.Header(); refused.Problem.Code != "unauthorized" || h.Get("Access-Control-Allow-Origin") != site ||
		!strings.Contains(strings.ToLower(h.Get("Access-Control-Expose-Headers")), "x-request-id") {
		t.Errorf("a refused request: %d %v", refused.Code, h)
	}
	for _, wrong := range []string{"app.example.com", "https://app.example.com/path", "https://*.example.com", "*"} {
		if _, err := newServer(web.Config{Origins: []string{site, wrong}}, &clock.Clock{}); err == nil || !strings.Contains(err.Error(), wrong) {
			t.Errorf("origin %s: %v", wrong, err)
		}
	}
}

func TestAPageOfEachSite(t *testing.T) {
	const page, own = "capacitor://localhost", "http://example.com"
	s := serve(t, web.Config{Origins: []string{"*"}}, func(r *web.Router) {
		r.Get("/", ok, web.Route{Access: web.Public(), ID: "read"})
		r.Post("/", ok, web.Route{Access: web.SignedIn(), ID: "write"})
	})
	for name, test := range map[string]struct {
		method, origin, header, value string
		code                          string
	}{
		"a token":                        {"POST", page, "Authorization", "ann", ""},
		"a cookie":                       {"POST", page, "Cookie", "session=1", "unauthorized"},
		"a cookie that only reads":       {"GET", page, "Cookie", "session=1", ""},
		"a cookie of the own page":       {"POST", own, "Cookie", "session=1", "unauthorized"},
		"a WebSocket without a sign-in":  {"GET", page, "Upgrade", "websocket", ""},
		"a mobile application, no token": {"POST", "", "X-App", "1", "unauthorized"},
	} {
		got := call(s, test.method, "/api/", "", "Origin", test.origin, test.header, test.value)
		if h := got.Header(); got.Problem.Code != test.code || test.origin != "" && h.Get("Access-Control-Allow-Origin") != "*" || h.Get("Access-Control-Allow-Credentials") != "" {
			t.Errorf("%s: %d %v %s", name, got.Code, h, got.Body)
		}
	}
	if got := call(s, "GET", "/api/", "", "Origin", page, "Upgrade", "websocket", "Cookie", "session=1"); got.Problem.Code != "" {
		t.Errorf("a WebSocket with a cookie: %d %s", got.Code, got.Body)
	}
	got := call(s, "OPTIONS", "/api/", "", "Origin", page, "Access-Control-Request-Method", "PATCH", "Access-Control-Request-Headers", "authorization,x-app")
	if other := call(s, "OPTIONS", "/api/", "", "Access-Control-Request-Method", "PATCH"); other.Problem.Code != "method_not_allowed" {
		t.Errorf("a program without an origin: %d %s", other.Code, other.Body)
	}
	if h := got.Header(); got.Code != http.StatusNoContent || h.Get("Access-Control-Allow-Origin") != "*" || h.Get("Access-Control-Allow-Headers") != "authorization,x-app" || !strings.Contains(h.Get("Access-Control-Allow-Methods"), "PATCH") {
		t.Errorf("preflight: %d %v", got.Code, h)
	}
}

func TestRateLimit(t *testing.T) {
	now := time.Date(2035, 1, 1, 12, 0, 0, 0, time.UTC)
	s, err := newServer(web.Config{}, clock.Stopped(func() time.Time { return now }), people{}, routes(func(r *web.Router) {
		r.Post("/login", ok, web.Route{Access: web.SignedIn(), ID: "login", RateLimit: web.RateLimit{Requests: 2, Per: time.Minute}})
		r.Post("/free", ok, web.Route{Access: web.Public(), ID: "free"})
	}))
	if err != nil {
		t.Fatal(err)
	}
	send := func(address, path string) (string, string) {
		r := httptest.NewRequest(http.MethodPost, "/api"+path, http.NoBody)
		r.RemoteAddr = address
		out := result{ResponseRecorder: httptest.NewRecorder()}
		s.ServeHTTP(out, r)
		_ = json.Unmarshal(out.Body.Bytes(), &out.Problem)
		return out.Problem.Code, out.Header().Get("Retry-After")
	}
	const ann, bob = "198.51.100.7:1", "198.51.100.8:1"
	for _, step := range []struct {
		after               time.Duration
		address, path       string
		code, retry, reason string
	}{
		{0, ann, "/login", "unauthorized", "", "the first request, and a refused sign-in counts"},
		{0, ann, "/login", "unauthorized", "", "the second request"},
		{0, ann, "/login", "too_many_requests", "30", "the limit"},
		{0, ann, "/free", "", "", "a different route"},
		{0, bob, "/login", "unauthorized", "", "a different address"},
		{29500 * time.Millisecond, ann, "/login", "too_many_requests", "1", "a part of a second is a full one"},
		{500 * time.Millisecond, ann, "/login", "unauthorized", "", "a refused request does not count"},
		{0, ann, "/login", "too_many_requests", "30", "only one request is free again"},
		{time.Hour, ann, "/login", "unauthorized", "", "the limit starts again"},
		{0, "[2001:db8:1:1::1]:1", "/login", "unauthorized", "", "IPv6"},
		{0, "[2001:db8:1:1::2]:1", "/login", "unauthorized", "", "the same IPv6 network"},
		{0, "[2001:db8:1:1::3]:1", "/login", "too_many_requests", "30", "the limit of the IPv6 network"},
		{0, "[2001:db8:1:2::1]:1", "/login", "unauthorized", "", "a different IPv6 network"},
	} {
		now = now.Add(step.after)
		if code, retry := send(step.address, step.path); code != step.code || retry != step.retry {
			t.Errorf("%s: %q, retry after %q", step.reason, code, retry)
		}
	}
	_, err = newServer(web.Config{}, &clock.Clock{}, routes(func(r *web.Router) {
		r.Post("/", ok, web.Route{Access: web.Public(), ID: "x", RateLimit: web.RateLimit{Requests: 5}})
	}))
	if err == nil || !strings.Contains(err.Error(), "POST /: web.RateLimit needs Requests and Per") {
		t.Errorf("a limit without Per: %v", err)
	}
}

func TestWebApp(t *testing.T) {
	const script = "/_app/immutable/a.js"
	files := fstest.MapFS{"index.html": {Data: []byte("page")}, script[1:]: {Data: []byte("script")}, script[1:] + ".br": {Data: []byte("small")}}
	s := serve(t, web.Config{}, func(r *web.Router) { r.WebApp(files) })
	html := []string{"Accept", "text/html,*/*"}
	for _, test := range []struct {
		path, accept, encoding string
		status                 int
		body, cache            string
	}{
		{"/", "text/html", "", 200, "page", "no-cache"},
		{"/albums/5", "text/html", "", 200, "page", "no-cache"},
		{"/", "", "", 200, "page", "no-cache"},
		{"/login", "*/*", "", 200, "page", "no-cache"},
		{"/login", "application/json", "", 404, "", ""},
		{"/login", "text/html;q=0, */*", "", 404, "", ""},
		{script, "*/*", "", 200, "script", "public, max-age=31536000, immutable"},
		{script, "*/*", "gzip, br", 200, "small", "public, max-age=31536000, immutable"},
		{script, "*/*", "gzip, br;q=0", 200, "script", "public, max-age=31536000, immutable"},
		{"/_app/old.js", "*/*", "", 404, "", ""},
		{"/files/plan.v2", "text/html", "", 200, "page", "no-cache"},
		{"/api/none", "text/html", "", 404, "", ""},
	} {
		header := []string{"Accept-Encoding", test.encoding}
		if test.accept != "" {
			header = append(header, "Accept", test.accept)
		}
		got := call(s, "GET", test.path, "", header...)
		if got.Code != test.status || test.body != "" && (got.Body.String() != test.body || got.Header().Get("Cache-Control") != test.cache) {
			t.Errorf("%+v: %d %s %v", test, got.Code, got.Body, got.Header())
		}
	}
	tag := call(s, "GET", "/", "", html...).Header().Get("ETag")
	if got := call(s, "GET", "/", "", append(html, "If-None-Match", tag)...); got.Code != 304 {
		t.Error(got.Code)
	}
}

func TestAnInputWithoutATypeName(t *testing.T) {
	type name struct {
		Name string `json:"name"`
	}
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Post("/one", func(_ context.Context, in struct {
			name
			Tags []struct {
				Text string `json:"text"`
			} `json:"tags"`
		},
		) (string, error) {
			return in.Name + in.Tags[0].Text, nil
		}, web.Route{Access: web.Public(), ID: "one"})
		r.Post("/two", func(_ context.Context, in struct {
			name
			Tags []struct {
				ID int `json:"id"`
			} `json:"tags"`
		},
		) (int, error) {
			return in.Tags[0].ID, nil
		}, web.Route{Access: web.Public(), ID: "two"})
	})
	if got := call(s, "POST", "/api/one", `{"name":"a","tags":[{"text":"b"}]}`); got.Body.String() != `"ab"` {
		t.Error(got.Body)
	}
	document := compact(t, call(s, "GET", "/api/openapi.json", "").Body.Bytes())
	for _, want := range []string{`"OneRequest":{`, `"TwoRequest":{`} {
		if !strings.Contains(document, want) {
			t.Errorf("no %s in %s", want, document)
		}
	}
}

type albums struct{}

func (albums) list(context.Context, struct{ User person }) ([]Role, error) { return nil, nil }

func TestTheDocumentShowsTheRule(t *testing.T) {
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Get("/albums", albums{}.list, web.Route{Access: web.Needs(Viewer)})
		r.Get("/public/{$}", ok, web.Route{Access: web.Public()})
	})
	document := compact(t, call(s, "GET", "/api/openapi.json", "").Body.Bytes())
	for _, want := range []string{
		`"operationId":"albumsList"`, `"/api/public/":{`, `"security":[{"bearer":[]}]`, `"x-permission":"viewer"`,
		`"security":[]`, `"Role":{"enum":["viewer","editor"],"type":"string"}`, `"items":{"$ref":"#/components/schemas/Role"}`,
	} {
		if !strings.Contains(document, want) {
			t.Errorf("no %s in %s", want, document)
		}
	}
}

type Owner struct {
	Name string `json:"name" minLength:"2"`
}

type Base struct {
	Hidden   *Owner `json:"hidden"`
	Reviewer *Owner `json:"reviewer"`
}

type Named struct {
	Reviewer *Owner `json:"reviewer,omitzero"`
}

type Badge struct {
	Issuer *Issuer `json:"issuer"`
}

type Issuer struct {
	Name string `json:"name"`
}

type Node struct {
	Named `json:"named"`
	Base
	Hidden  Owner             `json:"hidden"`
	Badge   *Badge            `json:"badge"`
	Next    *Node             `json:"next"`
	Role    *Role             `json:"role" doc:"null for a guest"`
	Format  *Format           `json:"format"`
	Tags    *[]string         `json:"tags"`
	Drawing *Drawing          `json:"drawing"`
	Skipped *Owner            `json:"skipped,omitzero"`
	Until   *time.Time        `json:"until,omitzero"`
	Choice  patch.Field[Role] `json:"choice,omitzero"`
	Owners  []*Owner          `json:"owners"`
	ByName  map[string]*Owner `json:"byName"`
}

func TestNull(t *testing.T) {
	type in struct {
		Filter  *Role             `query:"filter"`
		Limit   *int              `query:"limit"`
		Owner   *Owner            `json:"owner" doc:"null for a guest"`
		Role    *Role             `json:"role"`
		Node    *Node             `json:"node,omitzero"`
		Skipped *Role             `json:"skipped,omitzero"`
		Choice  patch.Field[Role] `json:"choice,omitzero"`
	}
	var got in
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Patch("/null", func(_ context.Context, in in) (*Node, error) { got = in; return &Node{}, nil }, web.Route{Access: web.Public(), ID: "null"})
	})

	node := `{"hidden":{"name":"ann"},"next":null,"role":null,"format":null,"tags":null,"drawing":null,"owners":[],"badge":null,"byName":{},"reviewer":null,"named":{}}`
	if res := call(s, "PATCH", "/api/null", `{"owner":null,"role":null,"choice":null,"node":`+node+`}`); res.Code != 200 || got.Owner != nil || got.Role != nil || got.Node == nil || !got.Choice.Set {
		t.Errorf("%d %s %+v", res.Code, res.Body, got)
	}
	for body, want := range map[string]string{
		`{"owner":{"name":"a"},"role":"boss","skipped":null,"node":null}`: "node must not be null; owner.name must have at least 2 characters; role must be one of viewer, editor; skipped must not be null",
		`{"owner":null,"role":null,"choice":"boss","node":` + strings.Replace(node, `"next":null`, `"next":{}`, 1) + `}`: "choice must be one of viewer, editor; " +
			"node.next must have the field badge; node.next must have the field byName; node.next must have the field drawing; node.next must have the field format; node.next must have the field hidden; " +
			"node.next must have the field named; node.next must have the field next; node.next must have the field owners; node.next must have the field reviewer; node.next must have the field role; node.next must have the field tags",
		`{"owner":{"name":null},"role":"editor"}`:                                                              "owner.name must be a text",
		`{"owner":null,"role":null,"node":` + strings.Replace(node, `"owners":[]`, `"owners":[null]`, 1) + `}`: "node.owners[0] must be an object",
	} {
		if res := call(s, "PATCH", "/api/null", body); res.Code != 422 || res.fields() != want {
			t.Errorf("%s:\ngot  %d %s\nwant %s", body, res.Code, res.fields(), want)
		}
	}

	document := compact(t, call(s, "GET", "/api/openapi.json", "").Body.Bytes())
	orNull := func(name string) string {
		return `"anyOf":[{"$ref":"#/components/schemas/` + name + `"},{"type":"null"}]`
	}
	for _, want := range []string{
		`"properties":{"choice":{` + orNull("Role") + `},"node":{"$ref":"#/components/schemas/Node"},"owner":{` + orNull("Owner") + `,"description":"null for a guest"},"role":{` + orNull("Role") + `},"skipped":{"$ref":"#/components/schemas/Role"}}`,
		`"properties":{"badge":{` + orNull("Badge") + `},"byName":{"additionalProperties":{"$ref":"#/components/schemas/Owner"},"type":"object"},"choice":{` + orNull("Role") + `},"drawing":{` + orNull("Drawing") + `},"format":{` + orNull("Format") + `},` +
			`"hidden":{"$ref":"#/components/schemas/Owner"},"named":{"$ref":"#/components/schemas/Named"},"next":{` + orNull("Node") + `},"owners":{"items":{"$ref":"#/components/schemas/Owner"},"type":"array"},"reviewer":{` + orNull("Owner") + `},"role":{` + orNull("Role") + `,"description":"null for a guest"},` +
			`"skipped":{"$ref":"#/components/schemas/Owner"},"tags":{"items":{"type":"string"},"type":["array","null"]},"until":{"format":"date-time","type":"string"}}`,
		`"Badge":{"additionalProperties":false,"properties":{"issuer":{` + orNull("Issuer") + `}}`, `"Issuer":{"additionalProperties"`,
		`"schema":{"$ref":"#/components/schemas/Role"}`, `"schema":{"format":"int64","type":"integer"}`, `"schema":{"$ref":"#/components/schemas/Node"}`,
	} {
		if !strings.Contains(document, want) {
			t.Errorf("no %s in %s", want, document)
		}
	}
}

type (
	Shape      string
	Format     uint8
	Box[T any] struct {
		Type Shape `json:"type"`
		Data any   `json:"data"`
	}
	circle struct {
		Radius int `json:"radius"`
	}
	cleared struct{}
	Drawing struct {
		Type Shape          `json:"type,omitzero"`
		Data jsontext.Value `json:"data"`
		Note string         `json:"note,omitzero"`
	}
	twoShapes struct {
		Type  Shape `json:"type"`
		Other Shape `json:"other"`
		Data  any   `json:"data"`
	}
	oddShape struct {
		Type Shape `json:"type"`
		Data any   `json:"data"`
	}
	noShape struct {
		Type Shape `json:"type"`
		Data any   `json:"data"`
	}
	draw struct {
		Format   Format    `json:"format"`
		Allowed  []Format  `json:"allowed,omitzero"`
		Drawings []Drawing `json:"drawings"`
	}
)

func (Shape) Values() []Shape   { return []Shape{"circle", "cleared"} }
func (Format) Values() []Format { return []Format{1, 2} }
func (Drawing) Variants() map[Shape]any {
	return map[Shape]any{"circle": circle{}, "cleared": cleared{}}
}
func (twoShapes) Variants() map[Shape]any { return map[Shape]any{"circle": circle{}} }
func (Box[T]) Variants() map[Shape]any {
	return map[Shape]any{"circle": struct {
		Side T `json:"side"`
	}{}}
}
func (noShape) Variants() map[Shape]any  { return nil }
func (oddShape) Variants() map[Shape]any { return map[Shape]any{"a circle": circle{}} }

func TestAUnionInJSONLines(t *testing.T) {
	s := serve(t, web.Config{}, func(r *web.Router) {
		r.Post("/draw", func(_ context.Context, in draw) (web.Response[web.Lines[Drawing]], error) {
			lines := web.Lines[Drawing]{Write: func(add func(Drawing) error) error {
				for _, drawing := range in.Drawings {
					if err := add(drawing); err != nil {
						return err
					}
					if drawing.Type == "error" {
						return apperr.Conflict("the drawing changed")
					}
				}
				return nil
			}}
			return web.Response[web.Lines[Drawing]]{Body: lines, Cookies: []*http.Cookie{{Name: "a", Value: "b"}}}, nil
		}, web.Route{Access: web.Public(), ID: "draw", Status: 200})
		r.Get("/box", func(context.Context, nothing) (Box[int], error) { return Box[int]{}, nil }, web.Route{Access: web.Public(), ID: "box"})
	})

	unknown := `{"type":"star","data":{"tips":5}}`
	got := call(s, "POST", "/api/draw", `{"format":2,"allowed":[1,2],"drawings":[{"type":"circle","data":{"radius":1}},`+unknown+`]}`)
	if want := `{"type":"circle","data":{"radius":1}}` + "\n" + unknown + "\n"; got.Code != 200 || got.Body.String() != want || got.Header().Get("Content-Type") != "application/jsonl" || got.Header().Get("Set-Cookie") != "a=b" {
		t.Errorf("%d %s %v", got.Code, got.Body, got.Header())
	}
	if got := call(s, "POST", "/api/draw", `{"format":1,"drawings":[{"type":"error","data":null}]}`); got.Code != 409 || strings.Contains(got.Body.String(), `"data"`) || got.Header().Get("Set-Cookie") != "" {
		t.Errorf("an error after the first line: %d %s", got.Code, got.Body)
	}
	if got := call(s, "POST", "/api/draw", `{"format":3,"drawings":[]}`); got.Code != 422 || got.fields() != "format must be one of 1, 2" {
		t.Errorf("a wrong number: %d %s", got.Code, got.Body)
	}

	document := compact(t, call(s, "GET", "/api/openapi.json", "").Body.Bytes())
	for _, want := range []string{
		`"content":{"application/jsonl":{"schema":{"$ref":"#/components/schemas/Drawing"}}}`,
		`"Drawing":{"discriminator":{"mapping":{"circle":"#/components/schemas/circleDrawing","cleared":"#/components/schemas/clearedDrawing"},"propertyName":"type"},` +
			`"oneOf":[{"$ref":"#/components/schemas/circleDrawing"},{"$ref":"#/components/schemas/clearedDrawing"}],"x-union-type":{"$ref":"#/components/schemas/Shape"}}`,
		`"circleDrawing":{"additionalProperties":false,"properties":{"data":{"$ref":"#/components/schemas/Circle"},"note":{"type":"string"},"type":{"const":"circle","type":"string"}},"required":["data","type"],"type":"object"}`,
		`"data":{}`, `"circleBoxInt":{`, `"data":{"$ref":"#/components/schemas/CircleBoxIntData"}`, `"allowed":{"items":{"$ref":"#/components/schemas/Format"},"type":"array"}`, `"Shape":{"enum":["circle","cleared"],"type":"string"}`, `"Format":{"enum":[1,2],"type":"integer"}`,
	} {
		if !strings.Contains(document, want) {
			t.Errorf("no %s in %s", want, document)
		}
	}
}

func TestStartupErrors(t *testing.T) {
	type twice struct {
		ID    int `path:"id"`
		Other int `json:"id"`
	}
	type upload struct {
		Content io.Reader `body:"*/*"`
	}
	for want, register := range map[string]routes{
		`GET /x: no access rule. Set Access in web.Route to web.Needs, web.SignedIn or web.Public`:                func(r *web.Router) { r.Get("/x", ok, web.Route{}) },
		`GET /x: "vewer" is not in web_test.Role.Values`:                                                          func(r *web.Router) { r.Get("/x", ok, web.Route{Access: web.Needs(Role("vewer"))}) },
		`GET /x: web.Needs has an empty permission. Use web.SignedIn if each user can use the route`:              func(r *web.Router) { r.Get("/x", ok, web.Route{Access: web.Needs("")}) },
		`GET /x: the route is public, so struct { User web_test.person }.User can be empty. Use *web_test.person`: func(r *web.Router) { r.Get("/x", albums{}.list, web.Route{Access: web.Public()}) },
		`GET /x/{id}: the path has {id}, and web_test.nothing has no field with path:"id"`:                        func(r *web.Router) { r.Get("/x/{id}", ok, web.Route{Access: web.Public()}) },
		`GET /x/{id}: web_test.twice has two fields with the name "id"`: func(r *web.Router) {
			r.Get("/x/{id}", func(context.Context, twice) (int, error) { return 0, nil }, web.Route{Access: web.Public()})
		},
		`POST /x: a route with an upload needs MaxBody in web.Route`: func(r *web.Router) {
			r.Post("/x", func(context.Context, upload) (int, error) { return 0, nil }, web.Route{Access: web.Public()})
		},
		`GET /y: GET /x has the same operation ID "ok". Set ID in web.Route`: func(r *web.Router) {
			r.Get("/x", ok, web.Route{Access: web.Public()})
			r.Get("/y", ok, web.Route{Access: web.Public()})
		},
		`GET /x: web_test.twoShapes has the method Variants, so it needs exactly one field with a json tag and the type web_test.Shape`: func(r *web.Router) {
			r.Get("/x", func(context.Context, nothing) (twoShapes, error) { return twoShapes{}, nil }, web.Route{Access: web.Public(), ID: "x"})
		},
		`GET /x: web_test.noShape.Variants is empty`: func(r *web.Router) {
			r.Get("/x", func(context.Context, nothing) (noShape, error) { return noShape{}, nil }, web.Route{Access: web.Public(), ID: "x"})
		},
		`POST /x: web_test.Drawing has the method Variants, so it must be a field of the input, and not the input`: func(r *web.Router) {
			r.Post("/x", func(context.Context, Drawing) (int, error) { return 0, nil }, web.Route{Access: web.Public(), ID: "x"})
		},
		`GET /x: web_test.oddShape: the variant "a circle" must have only letters, digits, dots, hyphens and underscores`: func(r *web.Router) {
			r.Get("/x", func(context.Context, nothing) (oddShape, error) { return oddShape{}, nil }, web.Route{Access: web.Public(), ID: "x"})
		},
		`GET /x: the handler has no name. Set ID in web.Route, or use a method`: func(r *web.Router) {
			r.Get("/x", func(context.Context, nothing) (int, error) { return 0, nil }, web.Route{Access: web.Public()})
		},
	} {
		_, err := newServer(web.Config{}, &clock.Clock{}, people{}, register)
		if err == nil || err.Error() != want {
			t.Errorf("got  %v\nwant %s", err, want)
		}
	}
	noFiles, err := newServer(web.Config{}, &clock.Clock{}, routes(func(r *web.Router) { r.WebApp(fstest.MapFS{}) }))
	if err != nil {
		t.Fatal("a command needs the files: ", err)
	}
	if err := noFiles.Start(t.Context()); err == nil || err.Error() != "the web application has no index.html. Build it before the server" {
		t.Error(err)
	}
	if _, err := newServer(web.Config{}, &clock.Clock{}, routes(func(r *web.Router) { r.Get("/x", ok, web.Route{Access: web.SignedIn()}) })); err == nil || err.Error() != "GET /x: the route needs a user, and no component calls SignIn in RegisterInputs" {
		t.Error(err)
	}
}

type (
	otherText struct {
		Title string `json:"title" validate:"required"`
	}
	otherNumber struct {
		Pages patch.Field[int] `json:"pages,omitzero" max:"9"`
	}
	otherBelow struct {
		Tasks  []otherBelow           `json:"tasks"`
		Labels map[string]*otherNames `json:"labels"`
	}
	otherNames struct {
		Names []string `json:"names" binding:"min=1"`
	}
	otherInUnion struct {
		Type Shape `json:"type"`
		Data any   `json:"data"`
	}
	otherData struct {
		Done bool `json:"done" valid:"required"`
	}
	otherRow struct {
		Name   string    `json:"name" gorm:"size:9" minLength:"1"`
		Hidden string    `json:"-" min:"1"`
		Owner  otherText `json:"-"`
		Code   otherCode `json:"code"`
	}
	// otherCode is a text in JSON, so its fields do not matter.
	otherCode struct {
		Digits string `validate:"required"`
	}
	otherHidden struct {
		otherText `json:"-"`
		Name      string `json:"name"`
	}
)

func (*otherCode) UnmarshalText([]byte) error { return nil }
func (otherInUnion) Variants() map[Shape]any  { return map[Shape]any{"done": otherData{}} }

func TestTheRulesOfOtherLibraries(t *testing.T) {
	const end = ", and gusset does not read it. Use a tag such as minLength or minimum"
	for want, register := range map[string]routes{
		`POST /x: web_test.otherText.Title has the tag "validate"` + end: otherInput[otherText],
		`POST /x: web_test.otherNumber.Pages has the tag "max"` + end:    otherInput[otherNumber],
		`POST /x: web_test.otherNames.Names has the tag "binding"` + end: otherInput[otherBelow],
		`POST /x: web_test.otherData.Done has the tag "valid"` + end: otherInput[struct {
			Changes []otherInUnion `json:"changes"`
		}],
		`GET /x: web_test.otherText.Title has the tag "validate"` + end: func(r *web.Router) {
			r.Get("/x", func(context.Context, struct{}) (otherText, error) { return otherText{}, nil }, web.Route{Access: web.Public(), ID: "x"})
		},
	} {
		_, err := newServer(web.Config{}, &clock.Clock{}, register)
		if err == nil || err.Error() != want {
			t.Errorf("got  %v\nwant %s", err, want)
		}
	}
	serve(t, web.Config{}, func(r *web.Router) {
		otherInput[struct{ otherRow }](r)
		r.Get("/x", func(context.Context, struct{}) (otherHidden, error) { return otherHidden{}, nil }, web.Route{Access: web.Public(), ID: "hidden"})
	})
}

func otherInput[In any](r *web.Router) {
	r.Post("/x", func(context.Context, In) (string, error) { return "", nil }, web.Route{Access: web.Public(), ID: "x"})
}

var reference = regexp.MustCompile(`"#/components/schemas/([^"]+)"`)

// compact returns an OpenAPI document without spaces. Each reference in it must have a target.
func compact(t *testing.T, document []byte) string {
	t.Helper()
	short, err := jsontext.AppendFormat(nil, document)
	if err != nil {
		t.Fatal(err)
	}
	var parts struct {
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(short, &parts); err != nil {
		t.Fatal(err)
	}
	for _, name := range reference.FindAllStringSubmatch(string(short), -1) {
		if parts.Components.Schemas[name[1]] == nil {
			t.Errorf("the schema %s is missing", name[1])
		}
	}
	return string(short)
}

func TestAStreamThatFailsEndsTheConnection(t *testing.T) {
	server := httptest.NewServer(serve(t, web.Config{}, func(r *web.Router) {
		r.Get("/export", func(context.Context, nothing) (web.Stream, error) {
			return web.Stream{Name: "a.csv", Write: func(w io.Writer) error {
				_, _ = io.WriteString(w, "title\n")
				return errors.New("the database stopped")
			}}, nil
		}, web.Route{Access: web.Public(), ID: "export"})
	}))
	defer server.Close()
	r, err := http.Get(server.URL + "/api/export")
	if err == nil {
		defer r.Body.Close()
		_, err = io.ReadAll(r.Body)
	}
	if err == nil {
		t.Error("the client cannot see that the content is not complete")
	}
}

func TestABackgroundProcessHasOnlyHealth(t *testing.T) {
	a, err := app.New(gusset.App{Only: gusset.WorkBackground, Modules: []gusset.Module{web.Module(web.Config{}), river.Module(river.Postgres), broadcast.Postgres(), {Name: "test", Layers: gusset.Layers{"all": {
		func() (*sql.DB, error) { return sql.Open("pgx", "postgres://nobody@127.0.0.1:1/none") },
		func() routes {
			return func(r *web.Router) { r.Get("/", ok, web.Route{Access: web.Public(), ID: "x"}) }
		},
	}}}}}.Spec(nothing{}, &clock.Clock{}, process.Info{}))
	if err != nil {
		t.Fatal(err)
	}
	background, _ := app.Find[server](a)
	for path, status := range map[string]int{"/api/": 404, "/livez": 200, "/readyz": 503} {
		if got := call(background, "GET", path, ""); got.Code != status {
			t.Errorf("%s: %d", path, got.Code)
		}
	}
}
