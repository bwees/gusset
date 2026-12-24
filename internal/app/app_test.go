package app_test

import (
	"testing"

	"github.com/bwees/gusset/internal/app"
)

type (
	config     struct{ Name string }
	database   struct{ config config }
	repository struct{ database *database }
	service    struct{ repository *repository }
)

func TestEachConstructorGetsItsParameters(t *testing.T) {
	calls := 0
	a, err := app.New(app.Spec{
		Values: []any{config{Name: "notes"}},
		Modules: []app.Module{one("service",
			func(r *repository) *service { return &service{r} },
			func(d *database, _ config) (*repository, error) { return &repository{d}, nil },
			func(c config) *database { calls++; return &database{c} },
		)},
	})
	if err != nil {
		t.Fatal(err)
	}
	s, found := app.Find[*service](a)
	if !found || s.repository.database.config.Name != "notes" {
		t.Errorf("the service is not complete: %+v", s)
	}
	if calls != 1 {
		t.Errorf("the constructor of the database ran %d times", calls)
	}
	if _, found := app.Find[*config](a); found {
		t.Error("found a component that no module builds")
	}
}

// one is a module with one layer.
func one(layer string, constructors ...any) app.Module {
	return app.Module{Name: "test", Layers: map[string][]any{layer: constructors}}
}
