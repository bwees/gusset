package app_test

import (
	"testing"

	"github.com/bwees/gusset/internal/app"
)

type memory struct{}

func (*memory) Save() {}

func TestAnInterfaceGetsTheOnlyComponentWithItsMethods(t *testing.T) {
	a := build(t, app.Spec{Modules: []app.Module{one("service", newFiles, newDisk)}})
	want, _ := app.Find[*disk](a)
	if f, _ := app.Find[*files](a); f.storage != want {
		t.Errorf("got %T", f.storage)
	}
}

func TestAConstructorSelectsOneOfTwoComponents(t *testing.T) {
	selected := func(_ *disk, s *s3) storage { return s }
	a := build(t, app.Spec{Modules: []app.Module{one("service", newFiles, newDisk, newS3, selected)}})
	want, _ := app.Find[*s3](a)
	if f, _ := app.Find[*files](a); f.storage != want {
		t.Errorf("got %T", f.storage)
	}
}

func TestAFakeReplacesAnInterface(t *testing.T) {
	selected := func(_ *disk, s *s3) storage { t.Error("the fake replaces this constructor"); return s }
	for name, constructors := range map[string][]any{
		"no component has the methods":           {newFiles},
		"one component has the methods":          {newFiles, newDisk},
		"a constructor returns the interface":    {newFiles, newDisk, newS3, selected},
		"the component also needs the interface": {newFiles, func(storage) *s3 { return &s3{} }},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &memory{}
			a := build(t, app.Spec{Modules: []app.Module{one("service", constructors...)}, Fakes: []any{fake}})
			if f, _ := app.Find[*files](a); f.storage != storage(fake) {
				t.Errorf("got %T", f.storage)
			}
		})
	}
}

func TestTheRulesAlsoApplyWithAFake(t *testing.T) {
	_, err := app.New(app.Spec{
		Rules:   map[string][]string{"controller": {}},
		Modules: []app.Module{{Name: "test", Layers: map[string][]any{"controller": {newFiles}, "repository": {newDisk}}}},
		Fakes:   []any{&memory{}},
	})
	wantError(t, err, "app_test.files (controller) uses app_test.disk (repository). Your rules permit a controller to use: nothing")
}

func TestAPartOfGussetNeverGetsAFake(t *testing.T) {
	a := build(t, app.Spec{Modules: []app.Module{one(app.PartLayer, newFiles, newDisk), one("service", func(storage) *b { return &b{} })}, Fakes: []any{&memory{}}})
	f, _ := app.Find[*files](a)
	if _, faked := f.storage.(*memory); faked {
		t.Errorf("got %T", f.storage)
	}
}

func build(t *testing.T, s app.Spec) *app.App {
	t.Helper()
	a, err := app.New(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
