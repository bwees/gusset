package config_test

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/internal/config"
)

type level string

func (l *level) UnmarshalText(text []byte) error {
	if string(text) != "high" {
		return errors.New("only high is possible")
	}
	*l = "HIGH"
	return nil
}

type mail struct {
	Host string `env:"HOST,required"`
	Port int    `env:"PORT" envDefault:"25"`
}

type workers struct {
	Min int `env:"MIN" envDefault:"1"`
	Max int `env:"MAX" envDefault:"4"`
}

func (w workers) Validate() error {
	if w.Min > w.Max {
		return errors.New("MIN must not be above MAX")
	}
	return nil
}

type settings struct {
	Mail    mail `envPrefix:"MAIL_"`
	Workers workers
	Keep    time.Duration `env:"KEEP" envDefault:"24h"`
	Site    url.URL       `env:"SITE"`
	Tags    []string      `env:"TAGS"`
	Level   level         `env:"LEVEL"`
	Debug   bool          `env:"DEBUG"`
	Rate    float64       `env:"RATE"`
	Title   string        `env:"-"`
	_       int
}

func TestEachTypeOfValue(t *testing.T) {
	var got settings
	err := config.Load(&got, map[string]string{"MAIL_HOST": "smtp", "KEEP": "10m", "SITE": "https://a.example/x", "TAGS": "a,b", "LEVEL": "high", "DEBUG": "true", "RATE": "0.5", "MAX": "9", "MIN": "", "MAX_FILE": ""})
	want := settings{Mail: mail{"smtp", 25}, Workers: workers{1, 9}, Keep: 10 * time.Minute, Site: url.URL{Scheme: "https", Host: "a.example", Path: "/x"}, Tags: []string{"a", "b"}, Level: "HIGH", Debug: true, Rate: .5}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
}

func TestAllMistakesAreInOneError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	err := config.Load(&settings{}, map[string]string{"MAIL_PORT": "x", "KEEP": "soon", "MIN": "1", "MIN_FILE": "x", "MAX_FILE": missing, "SITE": "%", "LEVEL": "low", "DEBUG": "maybe", "RATE": "fast"})
	const start = "MAIL_HOST is not set\n" +
		"MAIL_PORT=\"x\" is not a whole number that fits in int\n" +
		"MIN and MIN_FILE are both set. Remove one\n" +
		"MAX_FILE="
	want := start + "\"" + missing + "\": no such file or directory\n" +
		"KEEP=\"soon\" is not a duration, such as 24h or 10m\n" +
		"SITE is not a URL\n" +
		"LEVEL=\"low\" is not correct: only high is possible\n" +
		"DEBUG=\"maybe\" is not true or false\n" +
		"RATE=\"fast\" is not a number"
	wantError(t, err, want)
	wantError(t, config.Load(&settings{}, map[string]string{"MAIL_HOST": ""}), "MAIL_HOST is not set")
}

type mode string

func (mode) Values() []mode { return []mode{"fast", "safe"} }

type checked struct {
	Max      int64           `env:"MAX" envDefault:"0" minimum:"0"`
	Interval time.Duration   `env:"INTERVAL" envDefault:"1h" minimum:"1s" maximum:"24h"`
	Mode     mode            `env:"MODE" envDefault:"fast"`
	Modes    []mode          `env:"MODES"`
	Key      gusset.Secret   `env:"KEY" minLength:"8"`
	Tags     []string        `env:"TAGS" maxItems:"1"`
	Keys     []gusset.Secret `env:"KEYS" pattern:"^k"`
}

func TestTheTagsCheckAValue(t *testing.T) {
	var got checked
	correct := map[string]string{"MAX": "5", "INTERVAL": "24h", "MODE": "safe", "MODES": "fast,safe", "KEY": "12345678", "TAGS": "a", "KEYS": "k1,k2"}
	if err := config.Load(&got, correct); err != nil || !reflect.DeepEqual(got, checked{5, 24 * time.Hour, "safe", []mode{"fast", "safe"}, "12345678", []string{"a"}, []gusset.Secret{"k1", "k2"}}) {
		t.Errorf("%+v, %v", got, err)
	}
	wantError(t, config.Load(&checked{}, map[string]string{"MAX": "-1", "INTERVAL": "0s", "MODE": "slow", "MODES": "fast,slow", "KEY": "hunter2", "TAGS": "a,b"}),
		"MAX must be at least 0\nINTERVAL must be at least 1s\nMODE must be one of fast, safe\nMODES must be one of fast, safe\n"+
			"KEY must have at least 8 characters\nTAGS must have at most 1 item")
	wantError(t, config.Load(&checked{}, map[string]string{"INTERVAL": "25h"}), "INTERVAL must be at most 24h")
	wantError(t, config.Load(&checked{}, nil), "") // KEY is optional
	type wrongDefault struct {
		Max int `env:"MAX" envDefault:"0" minimum:"1"`
	}
	wantError(t, config.ForTest(&wrongDefault{}, func() {}), "MAX must be at least 1")
	type wrongTag struct {
		Interval time.Duration `env:"INTERVAL" envDefault:"1h" minimum:"soon"`
	}
	wantError(t, config.Load(&wrongTag{}, nil), `config_test.wrongTag.Interval: the tag minimum:"soon" is not a duration`)
}

func TestAValueFromAFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "host")
	if err := os.WriteFile(file, []byte("smtp \r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got settings
	if err := config.Load(&got, map[string]string{"MAIL_HOST_FILE": file}); err != nil || got.Mail.Host != "smtp " {
		t.Errorf("got %q, %v", got.Mail.Host, err)
	}
}

func TestValidate(t *testing.T) {
	wantError(t, config.Load(&settings{}, map[string]string{"MAIL_HOST": "smtp", "MIN": "5"}), "MIN must not be above MAX")
	wantError(t, config.ForTest(&settings{}, func() {}), "")
	var s settings
	wantError(t, config.ForTest(&s, func() { s.Workers.Min = 5 }), "MIN must not be above MAX")
}

func TestMistakesInTheStruct(t *testing.T) {
	type noTag struct{ Timeout time.Duration }
	type twice struct {
		One   mail `envPrefix:"MAIL_"`
		Other mail `envPrefix:"MAIL_"`
	}
	type taken struct {
		Level string `env:"LOG_LEVEL"`
	}
	type otherRule struct {
		Port int `env:"PORT" min:"1"`
	}
	wantError(t, config.Load(&otherRule{}, map[string]string{"PORT": "0"}), `config_test.otherRule.Port has the tag "min", and gusset does not read it. Use a tag such as minLength or minimum`)
	wantError(t, config.Load(&noTag{}, nil), "config_test.noTag.Timeout has no env tag. Add one, or make the field unexported")
	wantError(t, config.Load(&twice{}, map[string]string{"MAIL_HOST": "smtp"}), "MAIL_HOST is in config_test.mail.Host and config_test.mail.Host. Give one of them a different prefix\n"+
		"MAIL_PORT is in config_test.mail.Port and config_test.mail.Port. Give one of them a different prefix")
	wantError(t, config.Load(&taken{}, nil, "LOG_LEVEL"), "config_test.taken.Level has the variable LOG_LEVEL, which gusset reads itself. Use a different name")
}

func TestParts(t *testing.T) {
	type two struct {
		Main, Backup mail
		Workers      workers
	}
	parts, hints := config.Parts(two{Workers: workers{Min: 3}})
	if !slices.Equal(parts, []any{two{Workers: workers{Min: 3}}, workers{Min: 3}}) {
		t.Errorf("got %v", parts)
	}
	const want = "config_test.two has 2: Main, Backup. Ask for config_test.two"
	if got := hints[reflect.TypeFor[mail]()]; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDescribeHidesAPasswordInAURL(t *testing.T) {
	type database struct {
		Text string  `env:"TEXT" envDefault:"none"`
		URL  url.URL `env:"URL"`
	}
	var c database
	if err := config.Load(&c, map[string]string{"TEXT": "postgres://ann:secret@db/todo", "URL": "https://ann:secret@a.example"}); err != nil {
		t.Fatal(err)
	}
	want := []config.Variable{{Name: "TEXT", Value: "postgres://ann:xxxxx@db/todo", Default: "none"}, {Name: "URL", Value: "https://ann:xxxxx@a.example"}}
	if got := config.Describe(&c); !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

func wantError(t *testing.T, err error, want string) {
	t.Helper()
	got := ""
	if err != nil {
		got = err.Error()
	}
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
