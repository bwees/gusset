package uploads_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/uploads"
	"github.com/bwees/gusset/web"
)

const (
	maxFile = 100 << 20
	text    = "Water the roses"
	files   = "/api/tasks/7/files"
)

type config struct {
	Uploads uploads.Config `envPrefix:"UPLOAD_"`
	Files   string         `env:"FILES"`
}

type (
	startFile struct {
		Task string `path:"id"`
		Name string `query:"name" required:"true" maxLength:"20"`
		Size int64  `header:"Upload-Length"`
	}
	newFile struct {
		Task string `json:"task"`
		Name string `json:"name"`
	}
	person struct{ Name string }
)

// service moves the files into a folder, and reserves space for them.
type service struct {
	folder string

	mu       sync.Mutex
	reserved map[string]int64
	saved    []string
	failed   error // of the next Save
}

func (s *service) Start(_ context.Context, in startFile) (newFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.Task == "full" {
		return newFile{}, apperr.TooLarge("the task has no space")
	}
	s.reserved[in.Name] = in.Size
	return newFile{in.Task, in.Name}, nil
}

func (s *service) Save(_ context.Context, file newFile, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failed; err != nil {
		s.failed = nil
		return err
	}
	s.saved = append(s.saved, file.Name)
	delete(s.reserved, file.Name)
	return os.Rename(path, filepath.Join(s.folder, file.Task+"-"+file.Name))
}

func (s *service) Cancel(_ context.Context, file newFile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.reserved, file.Name)
	return nil
}

func (s *service) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = err
}

func (s *service) RegisterInputs(in *web.Inputs) {
	in.SignIn(func(_ context.Context, r *http.Request) (person, error) {
		if name := web.Token(r, "name"); name != "" {
			return person{name}, nil
		}
		return person{}, apperr.Unauthorized("sign in first")
	})
}

func (s *service) RegisterRoutes(r *web.Router) {
	r.Get("/tasks/{id}/files/{name}", func(_ context.Context, in struct {
		ID   string `path:"id"`
		Name string `path:"name"`
	},
	) (web.File, error) {
		return web.File{Name: in.Name, Content: web.Bytes(in.ID)}, nil
	}, web.Route{Access: web.Public(), ID: "download"})
	r.Uploads("/tasks/{id}/files", s.Start, s.Save, s.Cancel, web.Route{Access: web.Public(), MaxBody: maxFile})
	r.Uploads("/private", func(_ context.Context, in struct{ User person }) (person, error) { return in.User, nil },
		func(context.Context, person, string) error { return nil }, nil, web.Route{Access: web.SignedIn(), MaxBody: maxFile, Root: true})
}

func build(c config) gusset.App {
	return gusset.App{Modules: []gusset.Module{web.Module(web.Config{Origins: []string{"https://app.example.com"}}), uploads.Module(c.Uploads), {Name: "todo", Layers: gusset.Layers{"service": {
		func(c config) *service { return &service{folder: c.Files, reserved: map[string]int64{}} },
	}}}}}
}

type test struct {
	*gussettest.App
	*service
	t      *testing.T
	folder string
	parts  string
}

func start(t *testing.T, folder, parts string) *test {
	a := gussettest.New(t, build, gussettest.Options[config]{Config: func(c *config) { c.Files, c.Uploads.Dir = folder, parts }})
	return &test{a, a.Get[*service](), t, folder, parts}
}

func (a *test) send(method, path, body string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Tus-Resumable", "1.0.0")
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	return a.Visitor().Send(r)
}

func (a *test) create(name string, size int) (address string) {
	a.t.Helper()
	w := a.send("POST", files+"?name="+name, "", "Upload-Length", strconv.Itoa(size))
	if w.Code != http.StatusCreated {
		a.t.Fatal(w.Code, w.Body)
	}
	return w.Header().Get("Location")
}

func (a *test) part(address string, offset int, body string) *httptest.ResponseRecorder {
	return a.send("PATCH", address, body, "Upload-Offset", strconv.Itoa(offset), "Content-Type", "application/offset+octet-stream")
}

func (a *test) expect(w *httptest.ResponseRecorder, status int, want string) {
	a.t.Helper()
	got := w.Header().Get("Upload-Offset")
	if status >= http.StatusBadRequest {
		got = w.Body.String()
	}
	if w.Code != status || !strings.Contains(got, want) || w.Header().Get("X-Request-Id") == "" {
		a.t.Errorf("got %d %s, want %d %s", w.Code, got, status, want)
	}
}

func (a *test) content(name string) string {
	content, _ := os.ReadFile(filepath.Join(a.folder, "7-"+name))
	return string(content)
}

func (a *test) partFiles() int {
	list, _ := os.ReadDir(a.parts)
	return len(list)
}

func TestAnUploadContinuesAfterARestart(t *testing.T) {
	folder, parts := t.TempDir(), t.TempDir()
	var address string
	t.Run("the first process", func(t *testing.T) {
		a := start(t, folder, parts)
		address = a.create("plan.txt", len(text))
		a.expect(a.send("HEAD", address, ""), 200, "0")
		a.expect(a.part(address, 0, text[:5]), 204, "5")
	})
	moved := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(parts, moved); err != nil { // the operator changes UPLOAD_DIR
		t.Fatal(err)
	}
	a := start(t, folder, moved)
	a.expect(a.send("HEAD", address, ""), 200, "5")
	a.expect(a.part(address, 3, "x"), 409, `"code":"conflict"`)
	a.expect(a.part(address, 5, text[5:]+"more"), 413, `"code":"too_large"`)
	a.expect(a.part(address, 5, text[5:]), 204, "15")
	if a.content("plan.txt") != text {
		t.Errorf("%q", a.content("plan.txt"))
	}
	normal, _ := os.Create(filepath.Join(t.TempDir(), "normal"))
	defer normal.Close()
	want, _ := normal.Stat()
	if got, err := os.Stat(filepath.Join(folder, "7-plan.txt")); err != nil || got.Mode() != want.Mode() {
		t.Errorf("the saved file is %v, want %v", got, want.Mode())
	}
	// The client lost the last answer.
	a.expect(a.send("HEAD", address, ""), 200, "15")
	a.expect(a.part(address, 15, ""), 204, "15")
	if len(a.saved) != 1 {
		t.Errorf("Save ran for %v", a.saved)
	}
}

func TestALargeFile(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	content := strings.Repeat("0123456789abcdef", 70<<20/16) // two flushes and a part
	address := a.create("video", len(content))
	a.expect(a.part(address, 0, content[:40<<20]), 204, strconv.Itoa(40<<20))
	a.expect(a.part(address, 40<<20, content[40<<20:]), 204, strconv.Itoa(len(content)))
	if a.content("video") != content {
		t.Error("the file is different")
	}
}

func TestAnEmptyFile(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	a.create("empty", 0)
	if len(a.saved) != 1 {
		t.Error("Save did not run")
	}
	a.failed = apperr.Conflict("the task is closed")
	a.expect(a.send("POST", files+"?name=refused", "", "Upload-Length", "0"), 409, "the task is closed")
	a.failed = errors.New("no disk")
	a.expect(a.send("POST", files+"?name=failed", "", "Upload-Length", "0"), 500, "internal")
	if _, exists := a.reserved["failed"]; exists || a.partFiles() != 1 {
		t.Errorf("reserved: %v, files: %d", a.reserved, a.partFiles())
	}
}

func TestARefusedStart(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	for _, test := range []struct {
		path, size string
		status     int
		want       string
	}{
		{"/api/tasks/full/files?name=a", "5", 413, "the task has no space"},
		{files + "?name=a", strconv.Itoa(maxFile + 1), 413, `"code":"body_too_large"`},
		{files + "?name=a", "", 422, `"field":"Upload-Length"`},
		{files + "?name=a", "-1", 422, `"field":"Upload-Length"`},
		{files, "5", 422, `"field":"name"`},
	} {
		a.expect(a.send("POST", test.path, "", "Upload-Length", test.size), test.status, test.want)
	}
	for _, id := range []string{"none", "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "..%2fsecret"} {
		a.expect(a.part(files+"/parts/"+id, 0, "x"), 404, `"code":"not_found"`)
	}
	if len(a.reserved) != 0 || a.partFiles() != 0 {
		t.Errorf("reserved: %v, files: %d", a.reserved, a.partFiles())
	}
}

func TestAnErrorOfSave(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	address := a.create("refused", 1)
	a.failed = apperr.New(apperr.KindGone, "task_closed", "the task is closed")
	a.expect(a.part(address, 0, "x"), 410, `"code":"task_closed"`)
	a.expect(a.send("HEAD", address, ""), 404, "")
	if a.partFiles() != 0 {
		t.Error("the parts of a refused upload are there")
	}

	for name, again := range map[string]func(address string){
		"head":  func(address string) { a.expect(a.send("HEAD", address, ""), 200, "1") },
		"patch": func(address string) { a.expect(a.part(address, 1, ""), 204, "1") },
	} {
		address := a.create(name, 1)
		a.failed = errors.New("the disk is full")
		a.expect(a.part(address, 0, name[:1]), 500, `"code":"internal"`)
		again(address)
		if a.content(name) != name[:1] {
			t.Errorf("%s: Save did not run again", name)
		}
	}
}

func TestNoLogLineHasTheID(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)
	a := start(t, filepath.Join(t.TempDir(), "missing"), t.TempDir())
	address := a.create("a", 1)
	w := httptest.NewRequest(http.MethodPatch, a.URL()+address, strings.NewReader("x"))
	w.RequestURI = ""
	w.Header.Set("Tus-Resumable", "1.0.0")
	w.Header.Set("Upload-Offset", "0")
	w.Header.Set("Content-Type", "application/offset+octet-stream")
	if _, err := http.DefaultClient.Do(w); err != nil { // over the network, because the test kit has its own log
		t.Fatal(err)
	}
	if got := logs.String(); strings.Contains(got, filepath.Base(address)) || !strings.Contains(got, "/{upload} ") {
		t.Error(got)
	}
}

func TestTheAddressOfAnUpload(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	w := a.send("POST", "/api/tasks/a%2Fb%3F/files?name=a", "", "Upload-Length", "2")
	a.expect(a.part(w.Header().Get("Location"), 0, "x"), 204, "1")
	if got := a.send("HEAD", files+"/plan.txt", ""); got.Code != http.StatusOK || got.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("HEAD of a download at the same address: %d", got.Code)
	}
}

// The clock of the test is far from the time of the files, so the cleaner sees each file as old until the engine sets its time.
func TestTheCleanerDoesNotTouchAnUploadInUse(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	stop := make(chan struct{})
	var cleaner sync.WaitGroup
	cleaner.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				_ = a.Get[*gusset.Jobs]().RunSchedule(t.Context(), "uploads.clean")
			}
		}
	})
	for i := range 200 {
		address := a.create(strconv.Itoa(i), 2)
		a.expect(a.part(address, 0, "x"), 204, "1")
		a.expect(a.part(address, 1, "x"), 204, "2")
		a.expect(a.send("HEAD", address, ""), 200, "2")
	}
	close(stop)
	cleaner.Wait()
}

func TestAnUploadThatNobodyFinishes(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	address := a.create("cancelled", 5)
	a.expect(a.send("DELETE", address, ""), 204, "")
	a.expect(a.send("HEAD", address, ""), 404, "")
	if len(a.reserved) != 0 || a.partFiles() != 0 {
		t.Errorf("reserved: %v, files: %d", a.reserved, a.partFiles())
	}

	finished, abandoned := a.create("finished", 1), a.create("abandoned", 5)
	a.part(finished, 0, "x")
	a.Advance(23 * time.Hour)
	a.expect(a.part(abandoned, 0, "x"), 204, "1") // a new byte
	a.Advance(23 * time.Hour)
	a.expect(a.send("HEAD", abandoned, ""), 200, "1")
	a.expect(a.send("HEAD", finished, ""), 404, "")
	a.Advance(time.Hour)
	a.expect(a.send("HEAD", abandoned, ""), 404, "")
	if len(a.reserved) != 0 || a.partFiles() != 0 {
		t.Errorf("reserved: %v, files: %d", a.reserved, a.partFiles())
	}
}

func TestTheRuleProtectsEachPart(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	ann := []string{"Authorization", "Bearer ann", "Upload-Length", "5"}
	a.expect(a.send("POST", "/private", "", "Upload-Length", "5"), 401, "unauthorized")
	address := a.send("POST", "/private", "", ann...).Header().Get("Location")
	a.expect(a.part(address, 0, "x"), 401, "unauthorized")
	id := address[strings.LastIndex(address, "/"):]
	a.expect(a.part(files+"/parts"+id, 0, "x"), 404, "not_found") // a public route with the same ID
	head := a.send("HEAD", address, "", ann...)
	a.expect(head, 200, "0")
	for name, values := range head.Header() {
		if strings.Contains(strings.Join(values, ""), "ann") {
			t.Errorf("%s has the value of the application: %s", name, values)
		}
	}
}

func TestAnOldProxyRefusesPatch(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	address := a.create("a", 1)
	a.expect(a.send("POST", address, "x", "X-HTTP-Method-Override", "PATCH", "Upload-Offset", "0", "Content-Type", "application/offset+octet-stream"), 204, "1")
	a.expect(a.send("POST", address, "x"), 422, "X-HTTP-Method-Override")
}

func TestAPageOfADifferentOriginReadsTheHeaders(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	w := a.send("POST", files+"?name=a", "", "Upload-Length", "5", "Origin", "https://app.example.com")
	exposed := strings.ToLower(w.Header().Get("Access-Control-Expose-Headers"))
	for _, name := range []string{"location", "upload-offset", "upload-length"} {
		if !strings.Contains(exposed, name) {
			t.Errorf("no %s in %s", name, exposed)
		}
	}
}

// The network of the client ends without a message. The client then continues on a new connection.
func TestANewRequestStopsOneThatHangs(t *testing.T) {
	a := start(t, t.TempDir(), t.TempDir())
	address := a.create("plan.txt", len(text))
	hanging, err := net.Dial("tcp", strings.TrimPrefix(a.URL(), "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer hanging.Close()
	const first = 5
	if _, err := io.WriteString(hanging, "PATCH "+address+" HTTP/1.1\r\nHost: x\r\nTus-Resumable: 1.0.0\r\nUpload-Offset: 0\r\n"+
		"Content-Type: application/offset+octet-stream\r\nContent-Length: "+strconv.Itoa(len(text))+"\r\n\r\n"+text[:first]); err != nil {
		t.Fatal(err)
	}
	stored := func() bool {
		file, err := os.Stat(filepath.Join(a.parts, filepath.Base(address)))
		return err == nil && file.Size() == first
	}
	for end := time.Now().Add(5 * time.Second); !stored(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the first bytes did not arrive")
		}
	}
	send := func(method, body string, header map[string]string) *http.Response {
		r, err := http.NewRequest(method, a.URL()+address, bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Tus-Resumable", "1.0.0")
		for name, value := range header {
			r.Header.Set(name, value)
		}
		w, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		w.Body.Close()
		return w
	}
	began := time.Now()
	offset := send("HEAD", "", nil).Header.Get("Upload-Offset")
	if took := time.Since(began); offset != strconv.Itoa(first) || took > 5*time.Second {
		t.Fatalf("offset %s after %s", offset, took)
	}
	if w := send("PATCH", text[first:], map[string]string{"Upload-Offset": offset, "Content-Type": "application/offset+octet-stream"}); w.StatusCode != http.StatusNoContent {
		t.Error(w.Status)
	}
	if a.content("plan.txt") != text {
		t.Errorf("%q", a.content("plan.txt"))
	}
}

type routes func(r *web.Router)

func (f routes) RegisterRoutes(r *web.Router) { f(r) }

func TestStartupErrors(t *testing.T) {
	type withBody struct {
		Name string `json:"name"`
	}
	limited := web.Route{Access: web.Public(), MaxBody: 1}
	save := func(context.Context, string, string) error { return nil }
	begin := func(context.Context, struct{}) (string, error) { return "", nil }
	for want, register := range map[string]routes{
		"uploads /files: no access rule. Set Access in web.Route to web.Needs, web.SignedIn or web.Public": func(r *web.Router) {
			r.Uploads("/files", begin, save, nil, web.Route{MaxBody: 1})
		},
		"uploads /files: a route with an upload needs MaxBody in web.Route": func(r *web.Router) {
			r.Uploads("/files", begin, save, nil, web.Route{Access: web.Public()})
		},
		"uploads /files: a route with uploads has only Access, RateLimit, MaxBody, Timeout and Root": func(r *web.Router) {
			r.Uploads("/files", begin, save, nil, web.Route{Access: web.Public(), MaxBody: 1, Status: 200})
		},
		"uploads /files: uploads_test.withBody has a json or a body tag, and the start of an upload has no body. Send the values as query or header": func(r *web.Router) {
			r.Uploads("/files", func(context.Context, withBody) (string, error) { return "", nil }, save, nil, limited)
		},
		"r.Uploads needs uploads.Module. Add it to the modules": func(r *web.Router) { r.Uploads("/files", begin, save, nil, limited) },
	} {
		modules := []gusset.Module{web.Module(web.Config{}), {Name: "todo", Layers: gusset.Layers{"controller": {func() routes { return register }}}}}
		if !strings.HasPrefix(want, "r.Uploads") {
			modules = append(modules, uploads.Module(uploads.Config{}))
		}
		_, err := app.New(gusset.App{Modules: modules}.Spec(struct{}{}, &clock.Clock{}, process.Info{}))
		if err == nil || err.Error() != want {
			t.Errorf("got  %v\nwant %s", err, want)
		}
	}
}
