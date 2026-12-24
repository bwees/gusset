package pages_test

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var curl = regexp.MustCompile(`(?m)^\$ curl localhost:8080(\S+)(?: --json '(.*)')?\n(.+)$`)

// TestTheTutorial does what the page guide/getting-started.md says, from an empty folder.
func TestTheTutorial(t *testing.T) {
	if testing.Short() {
		t.Skip("it builds two programs")
	}
	page, err := os.ReadFile(filepath.Join(docs, "guide", tutorial))
	if err != nil {
		t.Fatal(err)
	}
	first := block.FindSubmatch(page)
	calls := curl.FindAllStringSubmatch(string(page), -1)
	if len(calls) != 6 {
		t.Fatalf("the page has %d calls of curl, want 6", len(calls))
	}
	empty, create, read, invalid, createAgain, readAgain := calls[0], calls[1], calls[2], calls[3], calls[4], calls[5]

	t.Run("step 1", func(t *testing.T) {
		folder := project(t, map[string]string{"main.go": string(first[2])})
		address := run(t, folder)
		request(t, address, empty)
	})
	t.Run("all steps", func(t *testing.T) {
		files := map[string]string{}
		for _, path := range must(filepath.Glob("../notes/*.go")) {
			files[filepath.Base(path)] = string(must(os.ReadFile(path)))
		}
		folder := project(t, files)
		command(t, folder, "go", "test", ".")
		if document := command(t, folder, "go", "run", ".", "openapi"); !strings.Contains(document, `"openapi": "3.1.0"`) {
			t.Errorf("the command openapi: %s", document)
		}
		address := run(t, folder)
		request(t, address, create)
		request(t, address, invalid)
		request(t, address, createAgain)
		time.Sleep(200 * time.Millisecond) // the job
		request(t, address, readAgain)
		read[3] = strings.Replace(read[3], `"words":0`, `"words":4`, 1) // the page reads it before it has the job
		request(t, address, read)
	})
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// project makes a module that uses this copy of gusset.
func project(t *testing.T, files map[string]string) (folder string) {
	t.Helper()
	folder = t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	command(t, folder, "go", "mod", "init", "example.com/notes")
	command(t, folder, "go", "mod", "edit", "-replace=github.com/bwees/gusset="+must(filepath.Abs(module)))
	command(t, folder, "go", "mod", "tidy")
	return folder
}

func command(t *testing.T, folder, name string, args ...string) string {
	t.Helper()
	c := exec.Command(name, args...)
	c.Dir = folder
	var failed strings.Builder
	c.Stderr = &failed
	out, err := c.Output()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s%s", name, args, err, out, failed.String())
	}
	return string(out)
}

// run builds and starts the program, and returns its address.
func run(t *testing.T, folder string) string {
	t.Helper()
	command(t, folder, "go", "build", "-o", "notes", ".")
	l := must(net.Listen("tcp", "127.0.0.1:0"))
	address := l.Addr().String()
	_ = l.Close()
	c := exec.Command(filepath.Join(folder, "notes"))
	c.Dir, c.Env = folder, append(os.Environ(), "WEB_ADDRESS="+address)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	for range 100 {
		if r, err := http.Get("http://" + address + "/readyz"); err == nil {
			_ = r.Body.Close()
			return address
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the program does not answer")
	return ""
}

// request does one curl of the page, and compares the answer.
func request(t *testing.T, address string, call []string) {
	t.Helper()
	path, body, want := call[1], call[2], call[3]
	var r *http.Response
	var err error
	if body == "" {
		r, err = http.Get("http://" + address + path)
	} else {
		r, err = http.Post("http://"+address+path, "application/json", strings.NewReader(body))
	}
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var got, expected map[string]any
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if _, ok := expected["requestId"]; ok {
		expected["requestId"] = got["requestId"]
	}
	if fmt.Sprint(got) != fmt.Sprint(expected) {
		t.Errorf("%s %s\ngot  %v\nwant %v", path, body, got, expected)
	}
}
