package gussettest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/river"
	"github.com/bwees/gusset/web"

	_ "github.com/ncruces/go-sqlite3/driver"
)

type testConfig struct {
	Web  web.Config
	File string `env:"FILE"`
	Mail struct {
		Host string `env:"MAIL_HOST,required"`
	}
	Members int `env:"MEMBERS" envDefault:"10"`
}

func (c testConfig) Validate() error {
	if c.Members < 1 {
		return errors.New("MEMBERS must be 1 or more")
	}
	return nil
}

type (
	mailTask   struct{ Title string }
	taskShared struct{ Title string }
	taskByID   struct {
		ID    int    `path:"id"`
		Title string `json:"title" minLength:"3"`
	}
)

type (
	mailer     interface{ Send(title string) error }
	mailClient struct{ host string }
)

func (mailClient) Send(string) error { return errors.New("the test sent a real mail") }

type (
	storage interface{ Save(name string) }
	disk    struct{}
	cloud   struct{}
)

func (disk) Save(string)  { panic("real disk") }
func (cloud) Save(string) { panic("real cloud") }

type service struct {
	clock  *gusset.Clock
	mailer mailer
	log    *Calls[string]
}

func (s *service) RegisterHandlers(h *gusset.Handlers) {
	h.Job(s.mail, gusset.HandlerOptions{Attempts: 4})
	h.Schedule("0 7 * * *", s.daily)
	h.EventEverywhere(s.clearCache)
}

func (s *service) mail(_ context.Context, j mailTask) error { return s.mailer.Send(j.Title) }
func (s *service) daily(context.Context) error {
	return s.log.Record(s.clock.Now().Format("Mon 15:04"))
}

func (s *service) clearCache(_ context.Context, e taskShared) error {
	time.Sleep(20 * time.Millisecond)
	return s.log.Record("cache " + e.Title)
}

type controller struct{ service *service }

func (c *controller) RegisterRoutes(r *web.Router) {
	r.Post("/tasks/{id}", c.rename, web.Route{Access: web.Public()})
	r.Get("/broken", c.broken, web.Route{Access: web.Public()})
	l := r.Live("/projects/{id}/live", web.LiveRoute{Access: web.Public()})
	l.Send(func(e taskShared) ([]web.Room, string) { return nil, e.Title }, web.LiveOptions{Name: "taskShared"})
	l.Send(func(e taskShared) ([]web.Room, string) { return nil, e.Title }, web.LiveOptions{Name: "shared"})
}

func (c *controller) rename(_ context.Context, in taskByID) (taskByID, error) { return in, nil }
func (c *controller) broken(context.Context, gusset.None) (string, error) {
	return "", errors.New("no such table: tasks")
}

func module(log *Calls[string]) gusset.Module {
	return gusset.Module{
		Name: "todo",
		Layers: gusset.Layers{"controller": {func(s *service) *controller { return &controller{s} }}, "service": {func(clock *gusset.Clock, m mailer, _ storage) *service {
			return &service{clock: clock, mailer: m, log: log}
		}}, "repository": {
			func(c testConfig) *mailClient { return &mailClient{c.Mail.Host} },
			func() *disk { return &disk{} }, func() *cloud { return &cloud{} },
			func(d *disk, _ *cloud) storage { return d },
		}},
	}
}

func withRiver(log *Calls[string]) func(testConfig) gusset.App {
	return func(c testConfig) gusset.App {
		m := module(log)
		m.Layers["database"] = []any{func() (*sql.DB, error) { return sql.Open("sqlite3", "file:"+c.File+"?_txlock=immediate") }}
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), river.Module(river.SQLite), m}}
	}
}

func options(t testing.TB, fakes ...any) Options[testConfig] {
	return Options[testConfig]{Fakes: fakes, Config: func(c *testConfig) { c.File = filepath.Join(t.TempDir(), "test.db") }}
}

func inMemory(log *Calls[string]) func(testConfig) gusset.App {
	return func(c testConfig) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), module(log)}}
	}
}

type fakeMailer struct{ Calls[string] }

func (f *fakeMailer) Send(title string) error { return f.Record(title) }

type fakeStorage struct{}

func (fakeStorage) Save(string) {}

func TestTimeAndBackgroundWork(t *testing.T) {
	for name, build := range map[string]func(*Calls[string]) func(testConfig) gusset.App{"river": withRiver, "memory": inMemory} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			log, mails := &Calls[string]{}, &fakeMailer{}
			a := New(t, build(log), options(t, mails, fakeStorage{}))
			equal := func(got []string, want ...string) {
				t.Helper()
				if !slices.Equal(got, want) {
					t.Errorf("got %q, want %q", got, want)
				}
			}

			mails.FailNext(3, errors.New("no answer"))
			a.Enqueue(mailTask{"now"})
			equal(mails.All(), "now")
			if err := a.Get[*gusset.Jobs]().Enqueue(t.Context(), mailTask{"later"}, gusset.EnqueueOptions{Delay: 5 * time.Minute}); err != nil {
				t.Fatal(err)
			}
			a.Advance(4 * time.Minute)
			equal(mails.All(), "now")
			a.Advance(time.Minute)
			equal(mails.All(), "now", "later")
			if jobs := a.Jobs[mailTask](); len(jobs) != 2 {
				t.Errorf("jobs: %v", jobs)
			}

			a.Publish(taskShared{"roses"})
			equal(log.All(), "cache roses")
			a.Advance(3 * 24 * time.Hour)
			a.Advance(24 * time.Hour)
			equal(log.All(), "cache roses", "Thu 12:05", "Fri 12:05")

			mails.FailNext(4, errors.New("no answer"))
			if err := a.Get[*gusset.Jobs]().Enqueue(t.Context(), mailTask{"never"}); err != nil {
				t.Fatal(err)
			}
			if got := a.GaveUp(); len(got) != 1 || got[0].Error != "no answer" || got[0].Attempts != 4 {
				t.Errorf("gave up: %v", got)
			}
		})
	}
}

// River also looks for due jobs, so it can start one between the two steps of StartDue.
func TestADueJobRunsOneTime(t *testing.T) {
	const jobs = 50
	mails := &fakeMailer{}
	a := New(t, withRiver(&Calls[string]{}), options(t, mails, fakeStorage{}))
	for i := range jobs {
		if err := a.Get[*gusset.Jobs]().Enqueue(t.Context(), mailTask{fmt.Sprint(i)}, gusset.EnqueueOptions{Delay: time.Minute}); err != nil {
			t.Fatal(err)
		}
	}
	a.now = a.now.Add(time.Minute)
	var looks sync.WaitGroup
	for range 4 {
		looks.Go(a.startDue)
	}
	looks.Wait()
	a.Settle()
	if got := len(mails.All()); got != jobs {
		t.Errorf("%d jobs ran %d times", jobs, got)
	}
}

// failing takes the first message of a test that fails.
type failing struct {
	testing.TB
	text    string
	cleanup []func()
}

func (f *failing) Failed() bool      { return f.text != "" }
func (f *failing) Cleanup(fn func()) { f.cleanup = append(f.cleanup, fn) }
func (f *failing) Fatal(args ...any) { f.Fatalf("%s", fmt.Sprint(args...)) }

func (f *failing) Fatalf(format string, args ...any) {
	if f.text == "" {
		f.text = fmt.Sprintf(format, args...)
	}
	runtime.Goexit()
}

func message(t *testing.T, test func(t testing.TB)) string {
	f := &failing{TB: t}
	run := func(fn func()) {
		done := make(chan struct{})
		go func() { defer close(done); fn() }()
		<-done
	}
	run(func() { test(f) })
	for _, fn := range slices.Backward(f.cleanup) {
		run(fn)
	}
	return f.text
}

func TestMessages(t *testing.T) {
	start := func(t testing.TB) *App {
		return New(t, withRiver(&Calls[string]{}), options(t, &fakeMailer{}, fakeStorage{}))
	}
	for name, test := range map[string]struct {
		run  func(t testing.TB)
		want string
	}{
		"internal error": {
			func(t testing.TB) { start(t).Visitor().Get[string]("/broken", nil) },
			`GET /broken answers 500 internal: something went wrong on the server
level=ERROR msg="request failed" method=GET route=/api/broken error="no such table: tasks"`,
		},
		"wrong input": {
			func(t testing.TB) { start(t).Visitor().Post[taskByID]("/tasks/{id}", taskByID{Title: "x"}) },
			`POST /tasks/{id} answers 422 invalid: the input is not valid
  title: must have at least 3 characters`,
		},
		"different code": {
			func(t testing.TB) {
				start(t).Visitor().Fails("conflict", "POST", "/tasks/{id}", taskByID{Title: "x"})
			},
			`POST /tasks/{id} answers 422 invalid: the input is not valid
  title: must have at least 3 characters
want the code "conflict"`,
		},
		"no failure": {
			func(t testing.TB) {
				start(t).Visitor().Fails("conflict", "POST", "/tasks/{id}", taskByID{Title: "roses"})
			},
			`POST /tasks/{id} answers 201 {"ID":0,"title":"roses"}
want the code "conflict"`,
		},
		"input without the ID": {
			func(t testing.TB) { start(t).Visitor().Post[taskByID]("/tasks/{id}", nil) },
			`POST /tasks/{id}: struct {} has no field with the tag path:"id"`,
		},
		"gave up": {
			func(t testing.TB) {
				m := &fakeMailer{}
				m.FailNext(4, errors.New("no answer"))
				a := New(t, withRiver(&Calls[string]{}), options(t, m, fakeStorage{}))
				if err := a.Get[*gusset.Jobs]().Enqueue(t.Context(), mailTask{"roses"}); err != nil { // without Settle
					t.Fatal(err)
				}
			},
			`work gave up. If the test expects this, call GaveUp:
  gussettest.mailTask gave up after 4 attempts: no answer
    payload: {"Title":"roses"}`,
		},
		"not done": {
			func(t testing.TB) {
				m := slowMailer{make(chan struct{})}
				a := New(t, withRiver(&Calls[string]{}), options(t, m, fakeStorage{}))
				a.patience = 50 * time.Millisecond
				defer func() { a.patience = settleTime; close(m.stop) }()
				a.Enqueue(mailTask{"roses"})
			},
			`work is not done after 50ms: gussettest.mailTask`,
		},
		"unused fake": {
			func(t testing.TB) {
				New(t, withRiver(&Calls[string]{}), options(t, &fakeMailer{}, fakeStorage{}, &strings.Builder{}))
			},
			`nothing uses the fake strings.Builder. Only an interface parameter of a constructor can get a fake. The application has these interfaces: gussettest.mailer, gussettest.storage`,
		},
		"configuration": {
			func(t testing.TB) {
				New(t, withRiver(&Calls[string]{}), Options[testConfig]{Config: func(c *testConfig) { c.Members = 0 }})
			},
			`the configuration of the test is not correct: MEMBERS must be 1 or more`,
		},
		"unknown live event": {
			func(t testing.TB) {
				screen := start(t).Visitor().Live("/projects/1/live")
				if got := screen.Events[string]("shared"); len(got) != 0 {
					t.Fatal(got)
				}
				screen.Events[string]("taskSharde")
			},
			`the endpoint /api/projects/1/live never sends the live event "taskSharde". It sends: taskShared, shared`,
		},
		"no component": {
			func(t testing.TB) { start(t).Get[*strings.Builder]() },
			`the application has no component *strings.Builder`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := message(t, test.run)
			if _, line, ok := strings.Cut(got, "\ntime="); ok {
				_, line, _ = strings.Cut(line, " ")
				line, _, _ = strings.Cut(line, " request_id=")
				got = got[:strings.Index(got, "\ntime=")+1] + line
			}
			if got != test.want {
				t.Errorf("got\n%s\n\nwant\n%s", got, test.want)
			}
		})
	}
}

type slowMailer struct{ stop chan struct{} }

func (m slowMailer) Send(string) error { <-m.stop; return nil }

func TestTwoApplicationsWithOnePortRunAtTheSameTime(t *testing.T) {
	onePort := func(struct{}) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(web.Config{Address: "127.0.0.1:1"})}}
	}
	if one, other := New(t, onePort).URL(), New(t, onePort).URL(); one == other {
		t.Errorf("both listen on %s", one)
	}
}
