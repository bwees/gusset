// Package config reads one Go struct from environment variables.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/bwees/gusset/internal/schema"

	"github.com/caarlos0/env/v11"
)

const (
	nameTag    = "env"
	defaultTag = "envDefault"
	prefixTag  = "envPrefix"
	fileSuffix = "_FILE"
	required   = "required"
	ignored    = "-"
)

// Load fills target, a pointer to a struct, from vars. The error has all mistakes. No other target can use the reserved
// names.
func Load(target any, vars map[string]string, reserved ...string) error {
	fields, errs := inspect(target)
	for _, f := range fields {
		if slices.Contains(reserved, f.name) {
			errs = append(errs, fmt.Errorf("%s has the variable %s, which gusset reads itself. Use a different name", f.path, f.name))
		}
	}
	for _, f := range fields {
		text, set, err := f.lookup(vars)
		if err == nil && !set && f.required {
			err = fmt.Errorf("%s is not set", f.name)
		}
		if err == nil {
			err = f.parse(text, set)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return validate(reflect.ValueOf(target).Elem())
}

// ForTest fills target with the defaults, and then calls change. A required variable can be empty.
func ForTest(target any, change func()) error {
	fields, errs := inspect(target)
	for _, f := range fields {
		if err := f.parse("", false); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	change()
	return validate(reflect.ValueOf(target).Elem())
}

// Variable is one line of the command config.
type Variable struct{ Name, Value, Default string }

// Describe lists the variables of a target that has its values.
func Describe(target any) []Variable {
	fields, _ := inspect(target)
	out := make([]Variable, len(fields))
	for i, f := range fields {
		out[i] = Variable{Name: f.name, Value: withoutPassword(f.value)}
		if f.tag.Get(defaultTag) != "" { // it has the type of the value, so a secret is hidden
			f.value = reflect.New(f.value.Type()).Elem()
			_ = f.parse("", false)
			out[i].Default = withoutPassword(f.value)
		}
	}
	return out
}

func withoutPassword(v reflect.Value) string {
	text := fmt.Sprint(v.Interface())
	if u, ok := reflect.TypeAssert[url.URL](v); ok {
		return u.Redacted()
	}
	if u, err := url.Parse(text); err == nil && u.User != nil {
		return u.Redacted()
	}
	return text
}

// Parts returns the struct and each struct in it, so that a constructor can ask for one of them. A type that is there more
// than one time is not a part. For such a type, hints says why.
func Parts(c any) (parts []any, hints map[reflect.Type]string) {
	root := reflect.ValueOf(c)
	found := map[reflect.Type][]string{}
	var walk func(v reflect.Value, name string)
	walk = func(v reflect.Value, name string) {
		if found[v.Type()] = append(found[v.Type()], name); len(found[v.Type()]) == 1 {
			parts = append(parts, v.Interface())
		}
		for i := range v.NumField() {
			if f := v.Type().Field(i); f.IsExported() && isNested(f) {
				walk(v.Field(i), strings.TrimPrefix(name+"."+f.Name, "."))
			}
		}
	}
	walk(root, "")
	hints = map[reflect.Type]string{}
	for t, names := range found {
		if len(names) > 1 {
			hints[t] = fmt.Sprintf("%s has %d: %s. Ask for %s", root.Type(), len(names), strings.Join(names, ", "), root.Type())
		}
	}
	return slices.DeleteFunc(parts, func(p any) bool { return hints[reflect.TypeOf(p)] != "" }), hints
}

// field is a struct field that has a variable.
type field struct {
	path     string // such as config.Mail.Host
	name     string // such as MAIL_HOST
	required bool
	tag      reflect.StructTag
	value    reflect.Value
}

func inspect(target any) (fields []field, errs []error) {
	owners := map[string]string{}
	var walk func(v reflect.Value, prefix string)
	walk = func(v reflect.Value, prefix string) {
		for i := range v.NumField() {
			f := v.Type().Field(i)
			path := v.Type().String() + "." + f.Name
			name, options, _ := strings.Cut(f.Tag.Get(nameTag), ",")
			switch {
			case !f.IsExported() || name == ignored:
				continue
			case isNested(f):
				walk(v.Field(i), prefix+f.Tag.Get(prefixTag))
				continue
			case name == "":
				errs = append(errs, fmt.Errorf("%s has no env tag. Add one, or make the field unexported", path))
				continue
			}
			if err := schema.CheckOtherRules(path, f.Tag); err != nil {
				errs = append(errs, err)
			}
			name = prefix + name
			if other, used := owners[name]; used {
				errs = append(errs, fmt.Errorf("%s is in %s and %s. Give one of them a different prefix", name, other, path))
			}
			owners[name] = path
			fields = append(fields, field{path, name, slices.Contains(strings.Split(options, ","), required), f.Tag, v.Field(i)})
		}
	}
	walk(reflect.ValueOf(target).Elem(), "")
	return fields, errs
}

func isNested(f reflect.StructField) bool {
	return f.Type.Kind() == reflect.Struct && f.Tag.Get(nameTag) == ""
}

// lookup finds the text in the variable, or in the file that the variable with the suffix names. An empty variable is not set,
// because a compose file often has one.
func (f field) lookup(vars map[string]string) (text string, set bool, err error) {
	text, path := vars[f.name], vars[f.name+fileSuffix]
	if path == "" {
		return text, text != "", nil
	}
	if text != "" {
		return "", false, fmt.Errorf("%s and %s are both set. Remove one", f.name, f.name+fileSuffix)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		if reason, ok := errors.AsType[*fs.PathError](err); ok {
			err = reason.Err
		}
		return "", false, fmt.Errorf("%s=%q: %w", f.name+fileSuffix, path, err)
	}
	return strings.TrimRight(string(content), "\r\n"), true, nil
}

// parse gives one field to the library env, so that an error belongs to exactly one variable.
func (f field) parse(text string, set bool) error {
	only := reflect.StructField{Name: "Value", Type: f.value.Type(), Tag: reflect.StructTag(strings.Replace(string(f.tag), nameTag+`:"`+f.tag.Get(nameTag)+`"`, nameTag+`:"VALUE"`, 1))}
	holder := reflect.New(reflect.StructOf([]reflect.StructField{only}))
	vars := map[string]string{}
	if set {
		vars["VALUE"] = text
	}
	if err := env.ParseWithOptions(holder.Interface(), env.Options{Environment: vars}); err != nil {
		if f.value.Type() == reflect.TypeFor[url.URL]() {
			return fmt.Errorf("%s is not a URL", f.name) // the text can contain a password
		}
		if !set {
			text = f.tag.Get(defaultTag)
		}
		return fmt.Errorf("%s=%q is not %s", f.name, text, expected(f.value.Type(), err))
	}
	f.value.Set(holder.Elem().Field(0))
	if !set && f.tag.Get(defaultTag) == "" {
		return nil // an optional variable
	}
	return f.check()
}

// check uses the tags of the input of a route, such as minimum. The message does not have the value, because it can be a
// secret.
func (f field) check() (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("%s: %v", f.path, v)
		}
	}()
	var errs []error
	for _, message := range schema.CheckTags(reflect.StructField{Name: f.name, Type: f.value.Type(), Tag: f.tag}, f.value) {
		errs = append(errs, fmt.Errorf("%s %s", f.name, message))
	}
	return errors.Join(errs...)
}

func expected(t reflect.Type, err error) string {
	switch {
	case t == reflect.TypeFor[time.Duration]():
		return "a duration, such as 24h or 10m"
	case t.Kind() == reflect.Bool:
		return "true or false"
	case t.Kind() >= reflect.Int && t.Kind() <= reflect.Uint64:
		return "a whole number that fits in " + t.Kind().String()
	case t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64:
		return "a number"
	}
	var all env.AggregateError
	if errors.As(err, &all) && len(all.Errors) == 1 {
		err = all.Errors[0]
	}
	if one, ok := errors.AsType[env.ParseError](err); ok {
		err = one.Err
	}
	return "correct: " + err.Error()
}

// validate calls Validate on the struct and on each struct in it.
func validate(v reflect.Value) error {
	var errs []error
	if checked, ok := reflect.TypeAssert[interface{ Validate() error }](v.Addr()); ok {
		errs = append(errs, checked.Validate())
	}
	for i := range v.NumField() {
		if f := v.Type().Field(i); f.IsExported() && isNested(f) {
			errs = append(errs, validate(v.Field(i)))
		}
	}
	return errors.Join(errs...)
}

// Environment is os.Environ as a map.
func Environment() map[string]string {
	return maps.Collect(func(yield func(string, string) bool) {
		for _, pair := range os.Environ() {
			if name, value, _ := strings.Cut(pair, "="); !yield(name, value) {
				return
			}
		}
	})
}
