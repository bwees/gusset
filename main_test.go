package gusset_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/web"
)

const envProgram = "GUSSET_TEST_PROGRAM"

// TestMain runs the program below when a test starts this binary again.
func TestMain(m *testing.M) {
	if os.Getenv(envProgram) != "" {
		gusset.Main(newProgram)
		return
	}
	os.Exit(m.Run())
}

type programConfig struct {
	Web      web.Config    `envPrefix:"WEB_"`
	Host     string        `env:"HOST,required"`
	Password gusset.Secret `env:"PASSWORD" envDefault:"hunter2"`
	Only     gusset.Work   `env:"ONLY"`
	Port     uint16        `env:"PORT_OF_PROGRAM"`
}

func newProgram(c programConfig) gusset.App {
	c.Web.Port = c.Port
	return gusset.App{Only: c.Only, Modules: []gusset.Module{web.Module(c.Web), {Name: "program", Layers: gusset.Layers{
		"all": {func(jobs *gusset.Jobs, process *gusset.Process) *operator { return &operator{jobs, process} }},
	}}}}
}

type operator struct {
	jobs    *gusset.Jobs
	process *gusset.Process
}

type greet struct {
	Name  string `arg:"name"`
	Loud  bool   `flag:"loud" help:"Use capital letters"`
	Times int    `flag:"times"`
}

func (o *operator) Migrate(context.Context) error { slog.Info("migrated"); return nil }
func (o *operator) OnStop(context.Context) error  { slog.Info("stopped"); return nil }

func (o *operator) RegisterRoutes(r *web.Router) {
	r.Post("/work", o.send, web.Route{Access: web.Public()})
	r.Get("/slow", o.slow, web.Route{Access: web.Public()})
	r.Get("/stop", o.stop, web.Route{Access: web.Public()})
}

func (o *operator) RegisterHandlers(h *gusset.Handlers) { h.Job(o.work) }

func (o *operator) RegisterCommands(c *gusset.Commands) {
	c.Add("greet", "Say hello", func(_ context.Context, in greet) (string, error) {
		if in.Loud {
			in.Name = strings.ToUpper(in.Name)
		}
		return strings.Repeat("hello "+in.Name+"\n", max(1, in.Times)), nil
	})
	c.Add("work", "Send a job", o.send)
}

func (o *operator) send(ctx context.Context, _ gusset.None) (gusset.None, error) {
	return gusset.None{}, o.jobs.Enqueue(ctx, work{"x"})
}

func (o *operator) work(ctx context.Context, _ work) error {
	slog.InfoContext(ctx, "worked", "id", gusset.RequestID(ctx))
	return nil
}

func (o *operator) slow(context.Context, gusset.None) (string, error) {
	slog.Info("slow request")
	time.Sleep(300 * time.Millisecond)
	return "done", nil
}

func (o *operator) stop(ctx context.Context, in gusset.None) (string, error) {
	o.process.Stop()
	o.process.Stop()
	return o.slow(ctx, in)
}

func program(env []string, args ...string) *exec.Cmd {
	c := exec.Command(os.Args[0], args...)
	c.Env = slices.Concat(env, []string{envProgram + "=1", "PATH=" + os.Getenv("PATH")})
	return c
}

func TestCommandsOfTheBinary(t *testing.T) {
	const host = "HOST=a.example"
	for name, test := range map[string]struct {
		env, args   []string
		code        int
		out, failed string // regular expressions for the complete text
	}{
		"your command":          {[]string{host}, []string{"greet", "-loud", "-times", "2", "ann"}, 0, "hello ANN\nhello ANN\n", ""},
		"wrong use":             {[]string{host}, []string{"greet"}, 1, "Usage: greet \\[flags\\] <name>\n(.*\n)*", "error: greet: wrong number of arguments. Want 1, got 0\n"},
		"help of a command":     {[]string{host}, []string{"greet", "-h"}, 0, "Usage: greet \\[flags\\] <name>\n(.*\n)*", ""},
		"unknown command":       {[]string{host}, []string{"reset"}, 1, "", `error: unknown command "reset". Run "\S+ help"` + "\n"},
		"help":                  {[]string{}, []string{"help"}, 0, "Commands:\n  serve +Run the application\n  help .*\n  config .*\n  migrate .*\n  health .*\n  openapi .*\n  greet +Say hello\n  work .*\n", ""},
		"migrate":               {[]string{host}, []string{"migrate"}, 0, "", `\S+ INFO  migrated` + "\n"},
		"a job from a command":  {[]string{host}, []string{"work"}, 1, "", "error: a command has its own process, and jobs in memory do not leave it. Add river.Module to send work to gusset_test.work\n"},
		"a wrong configuration": {[]string{"STOP_DELAY=soon"}, nil, 1, "", "error: the configuration is not correct:\nSTOP_DELAY=\"soon\" is not a duration, such as 24h or 10m\nHOST is not set\n"},
		"a wrong Only":          {[]string{host, "ONLY=jobs"}, nil, 1, "", `error: Only is "jobs". Use "web", "background", or an empty text for both\n(.*\n)*`},
		"config":                {[]string{host, "LOG_LEVEL=warn"}, []string{"config"}, 0, `VARIABLE +VALUE +DEFAULT\nLOG_LEVEL +WARN +INFO\nLOG_FORMAT +console +console\nMETRICS_ADDRESS *\nSTOP_DELAY +0s +0s\nPORT +8080 +8080\nWEB_ADDRESS *\n(.*\n)*HOST +a.example *\nPASSWORD +\[hidden\] +\[hidden\]\n(.*\n)*`, ""},
		"config with a port":    {[]string{host, "PORT=2", "PORT_OF_PROGRAM=3"}, []string{"config"}, 0, `(.*\n)*PORT +2 +3\n(.*\n)*`, ""},
		"health without PORT":   {[]string{host, "PORT_OF_PROGRAM=3"}, []string{"health"}, 1, "", "error: .*localhost:3/.*connection refused\n"},
		"health without server": {[]string{host, "PORT=2", "WEB_ADDRESS=127.0.0.1:1"}, []string{"health"}, 1, "", "error: .*127.0.0.1:1/.*connection refused\n"},
		"health with PORT":      {[]string{host, "PORT=2", "PORT_OF_PROGRAM=3"}, []string{"health"}, 1, "", "error: .*localhost:2/.*connection refused\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := program(test.env, test.args...)
			var out, failed bytes.Buffer
			c.Stdout, c.Stderr = &out, &failed
			err := c.Run()
			code := 0
			if exit, ok := errors.AsType[*exec.ExitError](err); ok {
				code = exit.ExitCode()
			}
			matches := func(pattern, text string) bool {
				return regexp.MustCompile(`\A(` + pattern + `)\z`).MatchString(text)
			}
			if code != test.code || !matches(test.out, out.String()) || !matches(test.failed, failed.String()) {
				t.Errorf("exit code %d\nstdout:\n%s\nstderr:\n%s", code, out.String(), failed.String())
			}
		})
	}
}

// server is a running program. lines has its log.
type server struct {
	*exec.Cmd
	address, metrics string
	lines            *bufio.Scanner
	seen             []string
}

func serve(t *testing.T, env ...string) *server {
	t.Helper()
	s := &server{Cmd: program(append(env, "HOST=x", "WEB_ADDRESS="+freeAddress(t), "METRICS_ADDRESS="+freeAddress(t)), "serve")}
	for _, pair := range s.Env {
		if name, value, _ := strings.Cut(pair, "="); name == "WEB_ADDRESS" {
			s.address = value
		} else if name == "METRICS_ADDRESS" {
			s.metrics = value
		}
	}
	log, err := s.StderrPipe()
	if err == nil {
		err = s.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Process.Kill(); _ = s.Wait() })
	s.lines = bufio.NewScanner(log)
	s.until(t, "web server")
	return s
}

func freeAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// until reads the log up to a line with text.
func (s *server) until(t *testing.T, text string) string {
	t.Helper()
	for s.lines.Scan() {
		s.seen = append(s.seen, s.lines.Text())
		if strings.Contains(s.lines.Text(), text) {
			return s.lines.Text()
		}
	}
	t.Fatalf("no line %q in\n%s", text, strings.Join(s.seen, "\n"))
	return ""
}

func get(t *testing.T, address string) (status int, body string) {
	t.Helper()
	r, err := http.Get("http://" + address)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	text, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(text)
}

func TestARunningServer(t *testing.T) {
	t.Parallel()
	s := serve(t, "LOG_LEVEL=debug")
	for _, path := range []string{"/livez", "/readyz"} {
		if status, body := get(t, s.address+path); status != http.StatusOK || body != "ok\n" {
			t.Errorf("%s: %d %s", path, status, body)
		}
	}
	if err := program([]string{"HOST=x", "WEB_ADDRESS=" + s.address}, "health").Run(); err != nil {
		t.Errorf("the command health: %v", err)
	}
	r, err := http.Post("http://"+s.address+"/api/work", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Body.Close()
	id := r.Header.Get("X-Request-Id")
	if line := s.until(t, "worked"); id == "" || !strings.HasSuffix(line, "worked id="+id+" request_id="+id) {
		t.Errorf("the job does not have the ID %s of its request: %s", id, line)
	}
	s.until(t, "handler done")
	get(t, s.address+"/api/none")

	_, metrics := get(t, s.metrics+"/metrics")
	for _, want := range []string{
		`http_server_request_duration_seconds_count{http_request_method="POST",http_response_status_code="204",http_route="/api/work"} 1`,
		`http_server_request_duration_seconds_count{http_request_method="GET",http_response_status_code="404",http_route="none"} 1`,
		`gusset_job_duration_seconds_count{handler="gusset_test.work",result="done"} 1`,
		`gusset_live_connections 0`, `gusset_live_slow_clients_total 0`, `go_goroutines `,
	} {
		if !strings.Contains(metrics, want) {
			t.Errorf("no %s in\n%s", want, metrics)
		}
	}
	if err := s.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	s.until(t, "stopped")
	if err := s.Wait(); err != nil {
		t.Errorf("exit after SIGTERM: %v", err)
	}
}

func TestTheStopFinishesARequest(t *testing.T) {
	t.Parallel()
	s := serve(t, "STOP_DELAY=400ms", "LOG_FORMAT=json")
	answer := make(chan string)
	go func() { _, body := get(t, s.address+"/api/slow"); answer <- body }()
	s.until(t, `"msg":"slow request"`)
	if err := s.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	s.until(t, `"msg":"stop"`)
	time.Sleep(50 * time.Millisecond)
	if status, _ := get(t, s.address+"/readyz"); status != http.StatusServiceUnavailable {
		t.Errorf("/readyz during STOP_DELAY: %d", status)
	}
	if status, _ := get(t, s.address+"/livez"); status != http.StatusOK {
		t.Errorf("/livez during STOP_DELAY: %d", status)
	}
	if body := <-answer; body != `"done"` {
		t.Errorf("the open request got %q", body)
	}
	s.until(t, `"msg":"stopped"`)
	if err := s.Wait(); err != nil {
		t.Errorf("exit after SIGINT: %v", err)
	}
}

func TestTheApplicationStopsItself(t *testing.T) {
	t.Parallel()
	s := serve(t)
	if status, body := get(t, s.address+"/api/stop"); status != http.StatusOK || body != `"done"` {
		t.Errorf("the request that stops the application got %d %q", status, body)
	}
	s.until(t, "stopped")
	if err := s.Wait(); err != nil {
		t.Errorf("exit after Stop: %v", err)
	}
}
