package pages_test

import (
	"database/sql"
	"errors"
	"slices"
	"testing"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/broadcast"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/config"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/river"
	"github.com/bwees/gusset/web"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

type Config struct {
	Web        web.Config  `envPrefix:"WEB_"`
	Only       gusset.Work `env:"ONLY"` // "web", "background", or empty for both
	URL        string      `env:"DB_URL" envDefault:"postgres://localhost/todo"`
	Bucket     string      `env:"BUCKET"`
	MinWorkers int         `env:"MIN_WORKERS" envDefault:"1"`
	MaxWorkers int         `env:"MAX_WORKERS" envDefault:"4"`
}

func (c Config) Validate() error {
	if c.MinWorkers > c.MaxWorkers {
		return errors.New("MIN_WORKERS must not be above MAX_WORKERS")
	}
	return nil
}

func Open(c Config) (*sql.DB, error) {
	db, err := sql.Open("pgx", c.URL)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(20)
	return db, nil
}

type (
	Storage     interface{ Name() string }
	DiskStorage struct{}
	S3Storage   struct{}
	FileService struct{ files Storage }
)

func (*DiskStorage) Name() string { return "disk" }
func (*S3Storage) Name() string   { return "s3" }

func NewStorage(c Config, disk *DiskStorage, s3 *S3Storage) Storage {
	if c.Bucket != "" {
		return s3
	}
	return disk
}

var todo = gusset.Module{Name: "todo", Layers: gusset.Layers{
	"service":    {func(files Storage) *FileService { return &FileService{files} }},
	"repository": {NewStorage, func() *DiskStorage { return &DiskStorage{} }, func() *S3Storage { return &S3Storage{} }},
	"database":   {Open},
}}

func New(c Config) gusset.App {
	return gusset.App{
		Only:    c.Only,
		Modules: []gusset.Module{todo, web.Module(c.Web), river.Module(river.Postgres), broadcast.Postgres()},
	}
}

func TestTheApplicationOfThePages(t *testing.T) {
	var c Config
	if err := config.Load(&c, map[string]string{"ONLY": "web", "BUCKET": "files"}); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(New(c).Spec(c, &clock.Clock{}, process.Info{}))
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := app.Find[*FileService](a); s.files.Name() != "s3" {
		t.Errorf("storage %q", s.files.Name())
	}
	if err := config.Load(&c, map[string]string{"MIN_WORKERS": "5"}); err == nil {
		t.Error("5 workers are above 4")
	}
}

type MailClient struct{ sent prometheus.Counter }

func NewMailClient(registry *prometheus.Registry) *MailClient {
	sent := prometheus.NewCounter(prometheus.CounterOpts{Name: "todo_mails_sent_total", Help: "Mails sent."})
	registry.MustRegister(sent)
	return &MailClient{sent: sent}
}

func TestAMetricOfTheApplication(t *testing.T) {
	a := gussettest.New(t, func(noConfig) gusset.App {
		return gusset.App{Modules: []gusset.Module{{Name: "todo", Layers: gusset.Layers{"repository": {NewMailClient}}}}}
	})
	a.Get[*MailClient]().sent.Inc()
	families, err := a.Get[*prometheus.Registry]().Gather()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(families, func(f *dto.MetricFamily) bool { return f.GetName() == "todo_mails_sent_total" }) {
		t.Error("the registry does not have the counter")
	}
}
