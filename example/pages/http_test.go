package pages_test

import (
	"cmp"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/web"
)

type Banner struct{}

func (b *Banner) RegisterMiddleware(m *web.Middleware) { m.Use(b.addHeader) }

func (b *Banner) addHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Notice", "The server restarts at 22:00")
		next.ServeHTTP(w, r)
	})
}

type TimeZone struct{ *time.Location }

type TimeZones struct{}

func (z *TimeZones) RegisterInputs(in *web.Inputs) { in.Resolve(z.fromHeader) }

func (z *TimeZones) fromHeader(ctx context.Context, r *http.Request) (TimeZone, error) {
	zone, err := time.LoadLocation(cmp.Or(r.Header.Get("X-Time-Zone"), "UTC"))
	if err != nil {
		return TimeZone{}, apperr.Invalid("the time zone is not known")
	}
	return TimeZone{zone}, nil
}

type Today struct{ Zone TimeZone }

type ImportTasks struct {
	Titles []string `json:"titles"`
}

type Imported struct {
	Added int `json:"added"`
}

type TaskController struct {
	known  map[string]bool
	shares ShareService
}

func (c *TaskController) RegisterRoutes(r *web.Router) {
	r.Get("/today", c.today, web.Route{Access: web.Public()})
	r.Get("/tasks/export", c.export, web.Route{Access: web.Public()})
	r.Post("/tasks/import", c.importTasks, web.Route{
		Access: web.Public(),
		Also:   []int{http.StatusOK},
	})
	r.Get("/changes", c.changes, web.Route{Access: web.Public()})
	r.Post("/busy", c.busy, web.Route{Access: web.Public()})
	r.Get("/s/{token}/file", c.shared, web.Route{Access: web.Public(), Root: true})
	r.Handle("GET /files/{name}", http.HandlerFunc(c.file), web.Route{Access: web.SignedIn()})
}

func (c *TaskController) file(w http.ResponseWriter, r *http.Request) {
	user, _ := web.UserOf[Guest](r.Context())
	content, err := c.open(user, r.PathValue("name"))
	if err != nil {
		web.WriteError(w, r, err)
		return
	}
	http.ServeContent(w, r, r.PathValue("name"), time.Time{}, content)
}

type ByToken struct {
	Token string `path:"token"`
}

func (c *TaskController) shared(ctx context.Context, in ByToken) (web.File, error) {
	file, content, err := c.shares.Open(ctx, in.Token)
	return web.File{Name: file.Name, Type: file.Type, Modified: file.CreatedAt, Content: content, Download: true}, err
}

type SharedFile struct {
	Name, Type string
	CreatedAt  time.Time
}

type ShareService struct{}

// Open has one link.
func (ShareService) Open(_ context.Context, token string) (SharedFile, io.ReadSeekCloser, error) {
	if token != "abc" {
		return SharedFile{}, nil, apperr.NotFound("this link does not exist")
	}
	return SharedFile{"garden.mp4", "video/mp4", time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)}, web.Bytes("a video"), nil
}

// open has one file for Ann.
func (c *TaskController) open(user Guest, name string) (io.ReadSeeker, error) {
	if user.ID != "ann" || name != "plan.txt" {
		return nil, apperr.NotFound("file %q not found", name)
	}
	return strings.NewReader("the plan"), nil
}

func (c *TaskController) today(ctx context.Context, in Today) (string, error) {
	return in.Zone.String(), nil
}

// importTasks answers 201 if it adds a task, and 200 if it knows all of them.
func (c *TaskController) importTasks(ctx context.Context, in ImportTasks) (web.Response[Imported], error) {
	added := 0
	for _, title := range in.Titles {
		if !c.known[title] {
			c.known[title] = true
			added++
		}
	}
	if added == 0 {
		return web.Response[Imported]{Status: http.StatusOK}, nil
	}
	return web.Response[Imported]{Body: Imported{Added: added}}, nil
}

func (c *TaskController) export(ctx context.Context, in gusset.None) (web.Stream, error) {
	return web.Stream{Name: "tasks.csv", Write: func(w io.Writer) error {
		_, err := io.WriteString(w, "title\nWater the roses\n")
		return err
	}}, nil
}

func (c *TaskController) busy(context.Context, gusset.None) (gusset.None, error) {
	return gusset.None{}, &apperr.Error{Kind: apperr.KindTooManyRequests, RetryAfter: time.Minute}
}

type ChangeType string

const (
	TaskAdded   ChangeType = "TaskAdded"
	TaskRemoved ChangeType = "TaskRemoved"
)

func (ChangeType) Values() []ChangeType { return []ChangeType{TaskAdded, TaskRemoved} }

type Added struct {
	Title string `json:"title"`
}

type Removed struct {
	ID int `json:"id"`
}

type Change struct {
	Type ChangeType `json:"type"`
	Data any        `json:"data"`
}

func (Change) Variants() map[ChangeType]any {
	return map[ChangeType]any{TaskAdded: Added{}, TaskRemoved: Removed{}}
}

func (c *TaskController) changes(ctx context.Context, in gusset.None) (web.Lines[Change], error) {
	return web.Lines[Change]{Write: func(add func(Change) error) error {
		if err := add(Change{TaskAdded, Added{"Water the roses"}}); err != nil {
			return err
		}
		return add(Change{TaskRemoved, Removed{7}})
	}}, nil
}

func TestRoutesOfThePages(t *testing.T) {
	browser := gussettest.New(t, func(c noConfig) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), {Name: "todo", Layers: gusset.Layers{"controller": {
			func() *Banner { return &Banner{} },
			func() *TimeZones { return &TimeZones{} },
			func() *guests { return &guests{} },
			func() *TaskController { return &TaskController{known: map[string]bool{}} },
		}}}}}
	}).Visitor()
	first := browser.Do("POST", "/tasks/import", ImportTasks{Titles: []string{"Water the roses"}})
	second := browser.Do("POST", "/tasks/import", ImportTasks{Titles: []string{"Water the roses"}})
	if first.Code != http.StatusCreated || second.Code != http.StatusOK || first.Header().Get("X-Notice") == "" {
		t.Errorf("%d, %d, %v", first.Code, second.Code, first.Header())
	}
	if got := browser.With("X-Time-Zone", "Europe/Berlin").Get[string]("/today", nil); got != "Europe/Berlin" {
		t.Errorf("time zone %q", got)
	}
	if got := browser.Do("GET", "/changes", nil).Body.String(); got != `{"type":"TaskAdded","data":{"title":"Water the roses"}}`+"\n"+`{"type":"TaskRemoved","data":{"id":7}}`+"\n" {
		t.Error(got)
	}
	if got := browser.Do("GET", "/tasks/export", nil); !strings.HasSuffix(got.Body.String(), "roses\n") || !strings.Contains(got.Header().Get("Content-Disposition"), "tasks.csv") {
		t.Errorf("%v %s", got.Header(), got.Body)
	}
	got := browser.Root().Do("GET", "/s/abc/file", nil)
	if got.Body.String() != "a video" || got.Header().Get("Content-Type") != "video/mp4" {
		t.Errorf("%v %s", got.Header(), got.Body)
	}
	if got := browser.Do("POST", "/busy", nil); got.Code != http.StatusTooManyRequests || got.Header().Get("Retry-After") != "60" {
		t.Errorf("%d %v", got.Code, got.Header())
	}
}

type guests struct{}

func (*guests) RegisterInputs(in *web.Inputs) { in.SignIn(guest) }

func TestAPlainHandlerOfThePages(t *testing.T) {
	a := gussettest.New(t, func(c noConfig) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), {Name: "todo", Layers: gusset.Layers{"controller": {
			func() *guests { return &guests{} },
			func() *TimeZones { return &TimeZones{} },
			func() *TaskController { return &TaskController{known: map[string]bool{}} },
		}}}}}
	})
	ann := a.Visitor().With("X-User", "ann")
	for path, want := range map[string]string{"plan.txt": "the plan", "none": `"code":"not_found"`} {
		answer := ann.Send(httptest.NewRequest(http.MethodGet, "/files/"+path, nil))
		if !strings.Contains(answer.Body.String(), want) {
			t.Errorf("%s: %s", path, answer.Body)
		}
	}
	if answer, err := http.Get(a.URL() + "/readyz"); err != nil || answer.StatusCode != http.StatusOK {
		t.Error(answer, err)
	}
}
