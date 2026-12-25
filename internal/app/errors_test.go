package app_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/bwees/gusset/internal/app"
)

type (
	storage interface{ Save() }
	disk    struct{}
	s3      struct{}
	files   struct{ storage storage }

	a struct{}
	b struct{}
	c struct{}
)

func (*disk) Save() {}
func (*s3) Save()   {}

func newDisk() *disk            { return &disk{} }
func newS3() *s3                { return &s3{} }
func newFiles(s storage) *files { return &files{s} }

func TestTheErrorsOfTheConstructors(t *testing.T) {
	for name, test := range map[string]struct {
		spec app.Spec
		want string
	}{
		"no component has the type": {
			modules(one("service", func(*database) *a { return &a{} }, func(*repository) *b { return &b{} })),
			"app_test.a needs *app_test.database, and no module builds it. Add its constructor to a layer\n" +
				"app_test.b needs *app_test.repository, and no module builds it. Add its constructor to a layer",
		},
		"no component has the type, with a hint": {
			app.Spec{Modules: []app.Module{one("service", func(*database) *a { return &a{} })}, Hints: map[reflect.Type]string{reflect.TypeFor[*database](): "there are 2"}},
			"app_test.a needs *app_test.database, but there are 2",
		},
		"no component has the methods": {
			modules(one("service", newFiles)),
			"app_test.files needs app_test.storage, and no component has its methods. Add the constructor of one that has them",
		},
		"two components have the methods": {
			modules(one("service", newFiles, newS3, newDisk)),
			"app_test.files needs app_test.storage, and 2 components have its methods: app_test.disk, app_test.s3. Add a constructor that returns app_test.storage",
		},
		"a circle": {
			modules(one("service", func(*b) *a { return &a{} }, func(*c) *b { return &b{} }, func(*a) *c { return &c{} })),
			"app_test.a needs app_test.b needs app_test.c needs app_test.a. Remove one of these parameters",
		},
		"a circle that a fake hides": {
			app.Spec{Modules: []app.Module{one("service", newFiles, func(storage) *a { return &a{} }, func(*a) storage { return nil })}, Fakes: []any{&memory{}}},
			"app_test.storage needs app_test.a needs app_test.storage. Remove one of these parameters",
		},
		"a missing constructor that a fake hides": {
			app.Spec{Modules: []app.Module{one("service", newFiles)}, Fakes: []any{&memory{}}},
			"app_test.files needs app_test.storage, and no component has its methods. Add the constructor of one that has them",
		},
		"two constructors for one type": {
			modules(app.Module{Name: "todo", Layers: map[string][]any{"service": {newDisk}}}, app.Module{Name: "admin", Layers: map[string][]any{"service": {newDisk}}}),
			`modules "todo" and "admin" both build *app_test.disk. Remove one`,
		},
		"a value and not a function": {
			modules(one("service", &disk{}, nil)),
			"module \"test\": a service needs a constructor function, got *app_test.disk\nmodule \"test\": a service needs a constructor function, got <nil>",
		},
		"a function that is not a constructor": {
			modules(one("service", func() {}, func() error { return nil }, func() (*a, *b) { return nil, nil })),
			"module \"test\": a constructor returns one component, or one component and an error, got func()\n" +
				"module \"test\": a constructor returns one component, or one component and an error, got func() error\n" +
				"module \"test\": a constructor returns one component, or one component and an error, got func() (*app_test.a, *app_test.b)",
		},
		"constructors that fail": {
			modules(one("service", func() (*a, error) { return nil, errors.New("no a") }, func() (*b, error) { return nil, errors.New("no b") },
				func(*a) *c { t.Error("the source of this constructor failed"); return &c{} })),
			"the constructor of app_test.a failed: no a\nthe constructor of app_test.b failed: no b",
		},
		"a constructor that returns nil": {
			modules(one("service", func() *a { return nil }, func() storage { return nil })),
			"the constructor of app_test.a returned nil\nthe constructor of app_test.storage returned nil",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := app.New(test.spec)
			wantError(t, err, test.want)
		})
	}
}

func TestTheRules(t *testing.T) {
	layers := map[string][]any{
		"controller": {func(storage) *a { return &a{} }},
		"service":    {func(*disk, *c) *b { return &b{} }, func() *c { return &c{} }},
		"repository": {newDisk},
		"empty":      {},
	}
	const (
		controller = "app_test.a (controller) uses app_test.disk (repository). Your rules permit a controller to use: service, empty"
		service    = "app_test.b (service) uses app_test.c (service). Your rules permit a service to use: repository"
	)
	for name, test := range map[string]struct {
		rules map[string][]string
		want  string
	}{
		"no rules":               {nil, ""},
		"all rules":              {map[string][]string{"controller": {"service", "empty"}, "service": {"repository"}}, controller + "\n" + service},
		"a layer without a rule": {map[string][]string{"service": {"repository"}}, service},
		"services use services":  {map[string][]string{"service": {"service", "repository"}}, ""},
		"nothing is permitted":   {map[string][]string{"controller": {}}, "app_test.a (controller) uses app_test.disk (repository). Your rules permit a controller to use: nothing"},
		"a wrong name":           {map[string][]string{"controler": {"service"}, "service": {"service", "repo", "repository"}}, "Rules: no module has the layer \"controler\"\nRules: no module has the layer \"repo\""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := app.New(app.Spec{Modules: []app.Module{{Name: "todo", Layers: layers}}, Rules: test.rules})
			wantError(t, err, test.want)
		})
	}
}

func TestEachLayerCanUseThePartsOfGusset(t *testing.T) {
	_, err := app.New(app.Spec{
		Rules:   map[string][]string{"service": {}},
		Values:  []any{config{}},
		Modules: []app.Module{one(app.PartLayer, newDisk), one("service", func(*disk, config) *a { return &a{} })},
	})
	wantError(t, err, "")
}

func TestAllErrorsOfTheConstructorsAreInOneResult(t *testing.T) {
	_, err := app.New(app.Spec{
		Rules:   map[string][]string{"service": {}, "unknown": {}},
		Modules: []app.Module{one("service", newFiles, func(*c, *database) *b { return &b{} }, func(*b) *c { return &c{} })},
		Fakes:   []any{context.Background()},
	})
	wantError(t, err, "nothing uses the fake context.backgroundCtx. Only an interface parameter of a constructor can get a fake. The application has these interfaces: app_test.storage\n"+
		"app_test.files needs app_test.storage, and no component has its methods. Add the constructor of one that has them\n"+
		"app_test.b needs *app_test.database, and no module builds it. Add its constructor to a layer\n"+
		"Rules: no module has the layer \"unknown\"\n"+
		"app_test.b (service) uses app_test.c (service). Your rules permit a service to use: nothing\n"+
		"app_test.c (service) uses app_test.b (service). Your rules permit a service to use: nothing\n"+
		"app_test.b needs app_test.c needs app_test.b. Remove one of these parameters")
}

func modules(m ...app.Module) app.Spec { return app.Spec{Modules: m} }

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
