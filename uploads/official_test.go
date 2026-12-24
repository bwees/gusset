package uploads_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bwees/gusset/apperr"
)

// envClient is a folder with tus-js-client in node_modules.
const envClient = "GUSSET_TEST_TUS_CLIENT"

// cut ends the body in the middle, as a lost connection does.
type cut struct {
	io.Reader
	io.Closer
}

func (c cut) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func TestTheOfficialClient(t *testing.T) {
	folder := os.Getenv(envClient)
	if folder == "" {
		t.Skip("set " + envClient)
	}
	saved, parts := t.TempDir(), t.TempDir()
	var a atomic.Pointer[test]
	a.Store(start(t, saved, parts))
	var requests atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		to, _ := url.Parse(a.Load().URL())
		front := httputil.NewSingleHostReverseProxy(to)
		if r.Method == http.MethodPatch && requests.Add(1) == 3 {
			r.Body = cut{io.LimitReader(r.Body, 400_000), r.Body}
			front.ErrorHandler = func(http.ResponseWriter, *http.Request, error) {}
			front.ServeHTTP(httptest.NewRecorder(), r)
			a.Store(start(t, saved, parts)) // the new process
			panic(http.ErrAbortHandler)
		}
		if r.Method == http.MethodPost {
			switch s := a.Load(); {
			case strings.HasSuffix(r.URL.RawQuery, "=disk"):
				s.fail(errors.New("the disk is full"))
			case strings.HasSuffix(r.URL.RawQuery, "=closed"):
				s.fail(apperr.Gone("the task is closed"))
			}
		}
		front.ServeHTTP(w, r)
	}))
	defer proxy.Close()

	cmd := exec.CommandContext(t.Context(), "node", "testdata/client.mjs", folder, proxy.URL+files)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"step":"lost connection and restart","value":"saved"}
{"step":"empty","value":"saved"}
{"step":"error of the disk","value":"saved"}
{"step":"refused by Save","value":"410 gone"}
{"step":"refused by Start","value":"422 invalid"}
{"step":"cancelled","value":"cancelled"}
`
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	content := strings.Repeat("0123456789abcdef", 5_000_000/16)
	for _, name := range []string{"plan", "disk"} {
		if a.Load().content(name) != content {
			t.Errorf("%s has %d bytes", name, len(a.Load().content(name)))
		}
	}
	if list, _ := os.ReadDir(parts); len(list) != 3 || len(a.Load().reserved) != 1 { // the finished ones, and the space of the refused one
		t.Errorf("files %v, reserved %v", list, a.Load().reserved)
	}
}
