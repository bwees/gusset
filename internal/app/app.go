// Package app builds an application from its constructors, and starts and stops it. It does not know the parts of gusset.
package app

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// PartLayer is the layer of the parts of gusset. Each other layer can use it.
const PartLayer = "part of gusset"

// valuesModule is the module of Spec.Values in a message.
const valuesModule = "configuration"

// Spec is everything that an application consists of.
type Spec struct {
	Modules []Module
	// Rules says which layers a layer can use. A layer without a rule can use each layer.
	Rules map[string][]string
	// Values are components that exist already, such as the configuration.
	Values []any
	// Hints say why there is no component of a type. Each text follows "needs <type>, but".
	Hints map[reflect.Type]string
	// Fakes replace the interfaces that they implement.
	Fakes []any
}

// Module is a named list of constructors, by layer.
type Module struct {
	Name   string
	Layers map[string][]any
}

// App is an application with all its components.
type App struct {
	components []component
	guards     []Guard
	migrations []hook
	steps      []step
	started    int // steps
	closed     bool
}

type component struct {
	layer string
	value any
}

// New builds each component and does all checks. It starts nothing.
func New(s Spec) (*App, error) {
	all, err := collect(s)
	if err != nil {
		return nil, err
	}
	missing := connect(all, s.Hints)
	order, circles := sortBySource(all)
	used, unused := replace(order, s.Fakes) // last, so that a fake does not hide a mistake
	if err := errors.Join(unused, missing, checkRules(all, s), circles); err != nil {
		return nil, err
	}
	a := &App{}
	if err := a.build(used); err != nil {
		return nil, errors.Join(err, a.close())
	}
	var parts []Part
	for _, c := range a.components {
		if p, ok := c.value.(Part); ok {
			parts = append(parts, p)
		}
	}
	if err := a.callMethods(parts); err != nil {
		return nil, errors.Join(err, a.close())
	}
	a.arrange(parts)
	return a, nil
}

// Find returns the component with the type T.
func Find[T any](a *App) (found T, ok bool) {
	for _, c := range a.components {
		if v, ok := c.value.(T); ok {
			return v, true
		}
	}
	return found, false
}

// build calls the constructors in this order. It leaves out a constructor whose source failed.
func (a *App) build(order []*constructor) error {
	var errs []error
	for _, c := range order {
		in := make([]reflect.Value, len(c.sources))
		for i, s := range c.sources {
			in[i] = s.value()
		}
		if slices.ContainsFunc(in, func(v reflect.Value) bool { return !v.IsValid() }) {
			continue
		}
		out := c.call(in)
		switch {
		case len(out) == 2 && !out[1].IsNil():
			errs = append(errs, fmt.Errorf("the constructor of %s failed: %w", short(c.out), out[1].Interface().(error)))
		case isNil(out[0]):
			errs = append(errs, fmt.Errorf("the constructor of %s returned nil", short(c.out)))
		default:
			c.value = out[0]
			if !a.has(out[0]) {
				a.components = append(a.components, component{c.layer, out[0].Interface()})
			}
		}
	}
	return errors.Join(errs...)
}

// has finds a component that a constructor selected, and that is thus in the list already.
func (a *App) has(selected reflect.Value) bool {
	return selected.Kind() == reflect.Interface && selected.Comparable() &&
		slices.ContainsFunc(a.components, func(c component) bool {
			return reflect.ValueOf(c.value).Comparable() && c.value == selected.Interface()
		})
}

func isNil(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return v.IsNil()
	default:
		return false
	}
}
