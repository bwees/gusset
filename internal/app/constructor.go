package app

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// constructor builds one component.
type constructor struct {
	module, layer string
	in            []reflect.Type
	out           reflect.Type
	call          func(in []reflect.Value) []reflect.Value

	sources []source // one for each parameter
	value   reflect.Value
}

// source gives the value of one parameter: a different constructor, or a fake.
type source struct {
	constructor *constructor
	fake        reflect.Value
}

func (s source) value() reflect.Value {
	if s.fake.IsValid() {
		return s.fake
	}
	return s.constructor.value
}

// collect returns the constructors in the same order at each start: by module, then by layer.
func collect(s Spec) ([]*constructor, error) {
	var all []*constructor
	var errs []error
	builds := map[reflect.Type]string{}
	add := func(c *constructor) {
		if other, exists := builds[c.out]; exists {
			errs = append(errs, fmt.Errorf("modules %q and %q both build %s. Remove one", other, c.module, c.out))
			return
		}
		builds[c.out] = c.module
		all = append(all, c)
	}
	for _, v := range s.Values {
		value := reflect.ValueOf(v)
		add(&constructor{
			module: valuesModule, layer: PartLayer, out: value.Type(),
			call: func([]reflect.Value) []reflect.Value { return []reflect.Value{value} },
		})
	}
	for _, m := range s.Modules {
		for _, layer := range slices.Sorted(maps.Keys(m.Layers)) {
			for _, fn := range m.Layers[layer] {
				t := reflect.TypeOf(fn)
				switch {
				case t == nil || t.Kind() != reflect.Func:
					errs = append(errs, fmt.Errorf("module %q: a %s needs a constructor function, got %v", m.Name, layer, t))
				case !isConstructor(t):
					errs = append(errs, fmt.Errorf("module %q: a constructor returns one component, or one component and an error, got %s", m.Name, t))
				default:
					add(&constructor{module: m.Name, layer: layer, in: slices.Collect(t.Ins()), out: t.Out(0), call: reflect.ValueOf(fn).Call})
				}
			}
		}
	}
	return all, errors.Join(errs...)
}

var errorType = reflect.TypeFor[error]()

func isConstructor(t reflect.Type) bool {
	outs := slices.Collect(t.Outs())
	return len(outs) > 0 && outs[0] != errorType && (len(outs) == 1 || len(outs) == 2 && outs[1] == errorType)
}

// connect finds the source of each parameter.
func connect(all []*constructor, hints map[reflect.Type]string) error {
	var errs []error
	for _, c := range all {
		for _, want := range c.in {
			from, err := find(all, c, want, hints)
			c.sources, errs = append(c.sources, source{constructor: from}), append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// replace gives a fake to each interface that it implements. It returns the constructors without those that a fake replaces.
func replace(all []*constructor, fakes []any) ([]*constructor, error) {
	used := make([]bool, len(fakes))
	var wanted []string
	fakeFor := func(t reflect.Type) (reflect.Value, bool) {
		at := slices.IndexFunc(fakes, func(f any) bool { return t.Kind() == reflect.Interface && reflect.TypeOf(f).Implements(t) })
		if at < 0 {
			return reflect.Value{}, false
		}
		used[at] = true
		return reflect.ValueOf(fakes[at]), true
	}
	for _, c := range all {
		for i, want := range c.in {
			if c.layer != PartLayer && want.Kind() == reflect.Interface {
				wanted = append(wanted, text(want))
				c.sources[i].fake, _ = fakeFor(want)
			}
		}
	}
	var unused []error
	slices.Sort(wanted)
	for i, f := range fakes {
		if !used[i] {
			unused = append(unused, fmt.Errorf("nothing uses the fake %s. Only an interface parameter of a constructor can get a fake. The application has these interfaces: %s",
				short(reflect.TypeOf(f)), list(slices.Compact(wanted), "none")))
		}
	}
	return slices.DeleteFunc(slices.Clone(all), func(c *constructor) bool {
		_, replaced := fakeFor(c.out)
		return replaced && c.layer != PartLayer
	}), errors.Join(unused...)
}

// find returns the constructor for a parameter of c. An interface gets the constructor that returns it, or the only
// component with its methods.
func find(all []*constructor, c *constructor, want reflect.Type, hints map[reflect.Type]string) (*constructor, error) {
	var matches []*constructor
	for _, other := range all {
		if other.out == want {
			return other, nil
		}
		if want.Kind() == reflect.Interface && other.out.Implements(want) {
			matches = append(matches, other)
		}
	}
	switch hint := hints[want]; {
	case hint != "":
		return nil, fmt.Errorf("%s needs %s, but %s", short(c.out), text(want), hint)
	case want.Kind() != reflect.Interface:
		return nil, fmt.Errorf("%s needs %s, and no module builds it. Add its constructor to a layer", short(c.out), text(want))
	case len(matches) == 0:
		return nil, fmt.Errorf("%s needs %s, and no component has its methods. Add the constructor of one that has them", short(c.out), text(want))
	case len(matches) > 1:
		names := make([]string, len(matches))
		for i, m := range matches {
			names[i] = short(m.out)
		}
		slices.Sort(names)
		return nil, fmt.Errorf("%s needs %s, and %d components have its methods: %s. Add a constructor that returns %s", short(c.out), text(want), len(matches), strings.Join(names, ", "), text(want))
	}
	return matches[0], nil
}

// checkRules refuses a constructor that asks for a layer that the rules do not permit, also through an interface.
func checkRules(all []*constructor, s Spec) error {
	var errs []error
	exists := map[string]bool{}
	for _, m := range s.Modules {
		for layer := range m.Layers {
			exists[layer] = true
		}
	}
	for _, layer := range slices.Sorted(maps.Keys(s.Rules)) {
		for _, l := range append([]string{layer}, s.Rules[layer]...) {
			if !exists[l] {
				errs = append(errs, fmt.Errorf("Rules: no module has the layer %q", l))
			}
		}
	}
	for _, c := range all {
		permitted, hasRule := s.Rules[c.layer]
		for _, source := range c.sources {
			used := source.constructor
			if !hasRule || used == nil || used.layer == PartLayer || slices.Contains(permitted, used.layer) {
				continue
			}
			errs = append(errs, fmt.Errorf("%s (%s) uses %s (%s). Your rules permit a %s to use: %s",
				short(c.out), c.layer, short(used.out), used.layer, c.layer, list(permitted, "nothing")))
		}
	}
	return errors.Join(errs...)
}

// sortBySource puts each constructor after its sources.
func sortBySource(all []*constructor) ([]*constructor, error) {
	var order, path []*constructor
	var errs []error
	seen := map[*constructor]bool{}
	var visit func(*constructor)
	visit = func(c *constructor) {
		if at := slices.Index(path, c); at >= 0 {
			names := ""
			for _, p := range path[at:] {
				names += short(p.out) + " needs "
			}
			errs = append(errs, fmt.Errorf("%s%s. Remove one of these parameters", names, short(c.out)))
			return
		}
		if seen[c] {
			return
		}
		seen[c] = true
		path = append(path, c)
		for _, s := range c.sources {
			if s.constructor != nil {
				visit(s.constructor)
			}
		}
		path = path[:len(path)-1]
		order = append(order, c)
	}
	for _, c := range all {
		visit(c)
	}
	return order, errors.Join(errs...)
}

func list(names []string, empty string) string {
	if len(names) == 0 {
		return empty
	}
	return strings.Join(names, ", ")
}

// folders is the part of a type parameter that Go adds, such as in session.Store[github.com/bwees/todo/schema.Session].
var folders = regexp.MustCompile(`[^\[\]*,/]+/`)

func text(t reflect.Type) string  { return folders.ReplaceAllString(t.String(), "") }
func short(t reflect.Type) string { return strings.TrimPrefix(text(t), "*") }
