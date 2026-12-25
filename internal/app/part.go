package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Part is a part of gusset, such as the web server. It says which methods of the components it calls.
type Part interface {
	Methods() []Method
	// Check runs after all methods, and returns all errors in what they declared.
	Check() error
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// Guard is a part that keeps other processes away while the components migrate.
type Guard interface {
	BeforeMigrate(ctx context.Context) (after func(), err error)
}

// Method is one method that gusset calls, if a component has it.
type Method struct {
	want reflect.Type
	call func(component any)
	// public is a method of an application, so gusset checks its name and its signature.
	public bool
}

// Calls is a method of an application. T is an interface with this one method.
func Calls[T any](call func(T)) Method {
	m := Finds(call)
	m.public = true
	return m
}

// Finds is for a part that a different part replaces, such as the storage of the jobs. An application can have methods with
// the same names.
func Finds[T any](found func(T)) Method {
	return Method{want: reflect.TypeFor[T](), call: func(c any) { found(c.(T)) }}
}

func (m Method) name() string { return m.want.Method(0).Name }

func (m Method) signature() string {
	return m.name() + strings.TrimPrefix(m.want.Method(0).Type.String(), "func")
}

// sameArgument reports whether a method has only the argument of m, such as *web.Router. No other method has a reason to take it.
// The methods of the lifecycle take a context, which is not a pointer.
func (m Method) sameArgument(method reflect.Type) bool {
	want := m.want.Method(0).Type
	return want.NumIn() == 1 && want.In(0).Kind() == reflect.Pointer && method.NumIn() == 2 && method.In(1) == want.In(0) // In(0) is the receiver
}

// callMethods checks the methods of each component, and calls them for the parts.
func (a *App) callMethods(parts []Part) error {
	var methods []Method
	for _, p := range parts {
		methods = append(methods, p.Methods()...)
	}
	public := append(slices.DeleteFunc(slices.Clone(methods), func(m Method) bool { return !m.public }), lifecycle...)
	var errs []error
	for _, c := range a.components {
		if c.layer != PartLayer {
			errs = append(errs, checkMethods(reflect.TypeOf(c.value), public))
		}
	}
	for _, m := range methods {
		for _, c := range a.components {
			if reflect.TypeOf(c.value).Implements(m.want) {
				m.call(c.value)
			}
		}
	}
	for _, p := range parts {
		errs = append(errs, p.Check())
	}
	return errors.Join(errs...)
}

// checkMethods finds each method that gusset does not call because of a mistake.
func checkMethods(t reflect.Type, public []Method) error {
	all := t
	if t.Kind() != reflect.Pointer {
		all = reflect.PointerTo(t)
	}
	var errs []error
	for found := range all.Methods() {
		at := slices.IndexFunc(public, func(m Method) bool { return m.name() == found.Name })
		misnamed := slices.IndexFunc(public, func(m Method) bool { return m.sameArgument(found.Type) && !all.Implements(m.want) })
		switch {
		case at < 0 && misnamed >= 0:
			errs = append(errs, fmt.Errorf("gusset does not call %s.%s. Rename it to %s", short(t), found.Name, public[misnamed].name()))
		case at < 0:
		case !all.Implements(public[at].want):
			errs = append(errs, fmt.Errorf("%s.%s has the wrong signature. Change it to %s", short(t), found.Name, public[at].signature()))
		case !t.Implements(public[at].want):
			errs = append(errs, fmt.Errorf("%s.%s needs a pointer. Return %s from the constructor", short(t), found.Name, all))
		}
	}
	return errors.Join(errs...)
}
