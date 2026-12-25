package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/bwees/gusset/internal/app"
)

type (
	router struct{ routes []string }
	// server is a part of gusset that calls RegisterRoutes.
	server struct {
		router router
		saves  int
		err    error
		*journal
	}
	notes       struct{}
	typingError struct{}
	wrongType   struct{}
	byValue     struct{}
	stopsWrong  struct{}
	ticket      struct{}
	helps       struct{ notes }
	orm         struct{}
)

func newServer() *server { return &server{journal: &journal{}} }

func (s *server) Methods() []app.Method {
	return []app.Method{
		app.Calls(func(c interface{ RegisterRoutes(r *router) }) { c.RegisterRoutes(&s.router) }),
		app.Finds(func(storage) { s.saves++ }),
	}
}
func (s *server) Check() error                { return s.err }
func (s *server) Start(context.Context) error { return s.add("start server") }
func (s *server) Stop(context.Context) error  { return s.add("stop server") }

func (*notes) RegisterRoutes(r *router)       { r.routes = append(r.routes, "/notes") }
func (*notes) Save()                          {}
func (*typingError) Routes(*router)           {}
func (*wrongType) RegisterRoutes(router)      {}
func (*helps) AddFiles(*router)               {}
func (*orm) RegisterModel(...any)             {}
func (*byValue) RegisterRoutes(*router)       {}
func (*stopsWrong) OnStop() error             { return nil }
func (*ticket) Save(context.Context) error    { return nil }
func (*ticket) Close(context.Context, string) {}

func TestAPartCallsTheMethodOfEachComponent(t *testing.T) {
	a := build(t, modules(one(app.PartLayer, newServer), one("repository", newNotes), one("provider", func(n *notes) storage { return n })))
	s, _ := app.Find[*server](a)
	if !slices.Equal(s.router.routes, []string{"/notes"}) {
		t.Errorf("got the routes %v", s.router.routes)
	}
	if s.saves != 1 {
		t.Errorf("found the component %d times", s.saves)
	}
}

func newNotes() *notes { return &notes{} }

func TestTheErrorsOfTheMethods(t *testing.T) {
	const signature = "app_test.wrongType.RegisterRoutes has the wrong signature. Change it to RegisterRoutes(*app_test.router)"
	for name, test := range map[string]struct {
		constructors []any
		want         string
	}{
		"a wrong name":           {[]any{func() *typingError { return &typingError{} }}, "gusset does not call app_test.typingError.Routes. Rename it to RegisterRoutes"},
		"one more method":        {[]any{func() *helps { return &helps{} }}, ""},
		"a method of a library":  {[]any{func() *orm { return &orm{} }}, ""},
		"a wrong signature":      {[]any{func() *wrongType { return &wrongType{} }}, signature},
		"a wrong OnStop":         {[]any{func() *stopsWrong { return &stopsWrong{} }}, "app_test.stopsWrong.OnStop has the wrong signature. Change it to OnStop(context.Context) error"},
		"a struct, no pointer":   {[]any{func() byValue { return byValue{} }}, "app_test.byValue.RegisterRoutes needs a pointer. Return *app_test.byValue from the constructor"},
		"names of other methods": {[]any{func() *ticket { return &ticket{} }}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := app.New(modules(one(app.PartLayer, newServer), one("service", test.constructors...)))
			wantError(t, err, test.want)
		})
	}
}

func TestAllErrorsOfThePartsAreInOneResult(t *testing.T) {
	part := func(err error) *server { s := newServer(); s.err = err; return s }
	type second struct{ *server }
	_, err := app.New(modules(one(app.PartLayer,
		func() *server { return part(errors.New("two routes")) },
		func() *second { return &second{part(errors.New("two jobs"))} },
	), one("service", func() *stopsWrong { return &stopsWrong{} })))
	wantError(t, err, "app_test.stopsWrong.OnStop has the wrong signature. Change it to OnStop(context.Context) error\ntwo routes\ntwo jobs")
}
