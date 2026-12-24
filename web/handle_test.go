package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/web"

	"github.com/coder/websocket"
)

func TestAPlainHandler(t *testing.T) {
	s := serve(t, web.Config{}, func(r *web.Router) {
		who := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, ok := web.UserOf[person](r.Context())
			if _, err := io.WriteString(w, r.PathValue("name")+" "+user.Name); err != nil || !ok {
				t.Error(user, ok, err)
			}
		})
		r.Handle("GET /files/{name}", who, web.Route{Access: web.Needs(Viewer)})
		r.Handle("PUT /drop", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := io.ReadAll(r.Body); err != nil {
				web.WriteError(w, r, err)
				return
			}
			web.WriteError(w, r, apperr.Gone("the box is closed"))
		}), web.Route{Access: web.Public(), MaxBody: 4, RateLimit: web.RateLimit{Requests: 2, Per: time.Minute}})
		r.WebApp(fstest.MapFS{"index.html": {Data: []byte("page")}})
	})
	for _, test := range []struct {
		method, path, body, authorization string
		status                            int
		want                              string
	}{
		{"GET", "/files/a.txt", "", "ann", 200, "a.txt ann"},
		{"GET", "/files/a.txt", "", "", 401, "unauthorized"},
		{"GET", "/files/a.txt", "", "ann editor", 403, "permission_missing"},
		{"PUT", "/drop", "1234", "", 410, "gone"},
		{"PUT", "/drop", "12345", "", 413, "body_too_large"},
		{"PUT", "/drop", "1", "", 429, "too_many_requests"},
		{"GET", "/drop", "", "", 200, "page"}, // a page of the web application with the same path
	} {
		got := call(s, test.method, test.path, test.body, "Authorization", test.authorization, "Accept", "text/html")
		if got.Code != test.status || got.Body.String() != test.want && got.Problem.Code != test.want {
			t.Errorf("%s %s: %d %s", test.method, test.path, got.Code, got.Body)
		}
	}
	if document := call(s, "GET", "/api/openapi.json", "").Body.String(); strings.Contains(document, "/files") {
		t.Error("the plain route is in the OpenAPI document")
	}
}

func TestAPlainHandlerCanUpgradeAndFlush(t *testing.T) {
	server := httptest.NewServer(serve(t, web.Config{}, func(r *web.Router) {
		r.Handle("GET /api/agent", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			_ = socket.Write(r.Context(), websocket.MessageText, []byte("hello"))
			_ = socket.Close(websocket.StatusNormalClosure, "")
		}), web.Route{Access: web.Public()})
		r.Handle("GET /api/progress", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "data: 1\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}), web.Route{Access: web.Public()})
	}))
	defer server.Close()
	socket, _, err := websocket.Dial(t.Context(), server.URL+"/api/agent", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, message, err := socket.Read(t.Context()); err != nil || string(message) != "hello" {
		t.Errorf("%s, %v", message, err)
	}
	r, err := http.Get(server.URL + "/api/progress")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	first := make([]byte, 7)
	if _, err := io.ReadFull(r.Body, first); err != nil || string(first) != "data: 1" {
		t.Errorf("%s, %v", first, err)
	}
}

func TestStartupErrorsOfAPlainHandler(t *testing.T) {
	for want, route := range map[string]web.Route{
		"GET /x: no access rule. Set Access in web.Route to web.Needs, web.SignedIn or web.Public": {},
		"GET /x: a route with an http.Handler has only Access, RateLimit, MaxBody and Timeout":     {Access: web.Public(), ID: "x"},
	} {
		_, err := newServer(web.Config{}, &clock.Clock{}, people{}, routes(func(r *web.Router) { r.Handle("GET /x", http.NotFoundHandler(), route) }))
		if err == nil || err.Error() != want {
			t.Errorf("got  %v\nwant %s", err, want)
		}
	}
}
