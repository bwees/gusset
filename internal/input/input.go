// Package input reads a request into a struct. The tags of the fields say where each value comes from.
package input

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/bwees/gusset/internal/schema"
)

const (
	inPath, inQuery, inHeader, inCookie = "path", "query", "header", "cookie"

	jsonTag     = "json"
	bodyTag     = "body" // the content types of an upload
	defaultTag  = "default"
	requiredTag = "required"
	noJSON      = "-"
	omit        = "omit" // omitzero or omitempty

	// JSON is the content type of a body with fields.
	JSON = "application/json"
)

var parameterTags = []string{inPath, inQuery, inHeader, inCookie}

// Types are the types that a field can have without a tag.
type Types struct {
	// User is the type of the signed-in user, or nil.
	User reflect.Type
	// Resolvers find the values of the other types in the request.
	Resolvers map[reflect.Type]Resolver
}

// Resolver finds one value.
type Resolver func(ctx context.Context, r *http.Request) (any, error)

// Shape is an input struct that Inspect accepted.
type Shape struct {
	// HasUser says that the struct has a field for the user. UserOptional says that this field is a pointer.
	HasUser, UserOptional bool
	// UserField is the name of that field for a message.
	UserField string
	// Resolved are the types of the fields that a Resolver fills.
	Resolved []reflect.Type

	t         reflect.Type
	name      string // for the schemas
	params    []field
	body      []field
	user      []int
	resolvers []resolved
	upload    []int
	accept    []string
}

// field is a value that a client sends.
type field struct {
	index    []int
	in, name string // in is empty for a field of the JSON body
	required bool
	fallback string
	value    schema.Value
}

type resolved struct {
	index   []int
	resolve Resolver
}

// IsUpload reports whether the handler gets the raw body.
func (s *Shape) IsUpload() bool { return s.upload != nil }

// HasBody reports whether a field comes from the body of the request.
func (s *Shape) HasBody() bool { return s.IsUpload() || len(s.body) > 0 }

var pathNames = regexp.MustCompile(`\{([^}.$]+)(\.\.\.)?\}`)

// Inspect checks the input struct t of the route with this path. name is for the schemas of a struct without a name.
func Inspect(t reflect.Type, name, path string, types Types, doc *schema.Document) (*Shape, error) {
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("the input %s must be a struct", t)
	}
	if schema.IsUnion(t) {
		return nil, fmt.Errorf("%s has the method Variants, so it must be a field of the input, and not the input", t)
	}
	s := &Shape{t: t, name: cmp.Or(t.Name(), name)}
	var complete []int // the index of an embedded struct that has one source as a whole
	for _, f := range reflect.VisibleFields(t) {
		if complete != nil && len(f.Index) > len(complete) && slices.Equal(f.Index[:len(complete)], complete) {
			continue
		}
		if s.addWithoutTag(f, types) {
			complete = f.Index
			continue
		}
		if err := s.addWithTag(f, doc); err != nil {
			return nil, err
		}
	}
	return s, s.check(path)
}

// addWithoutTag adds a field whose type says where the value comes from.
func (s *Shape) addWithoutTag(f reflect.StructField, types Types) bool {
	if !f.IsExported() {
		return false
	}
	pointer := f.Type.Kind() == reflect.Pointer && f.Type.Elem() == types.User
	if types.User != nil && (f.Type == types.User || pointer) {
		s.HasUser, s.UserOptional, s.user = true, pointer, f.Index
		s.UserField = s.t.String() + "." + f.Name
		return true
	}
	resolve, known := types.Resolvers[f.Type]
	if known {
		s.Resolved, s.resolvers = append(s.Resolved, f.Type), append(s.resolvers, resolved{f.Index, resolve})
	}
	return known
}

func (s *Shape) addWithTag(f reflect.StructField, doc *schema.Document) error {
	name := s.t.String() + "." + f.Name
	at := slices.IndexFunc(parameterTags, func(tag string) bool { return f.Tag.Get(tag) != "" })
	jsonName, options, _ := strings.Cut(f.Tag.Get(jsonTag), ",")
	switch {
	case !f.IsExported() && !f.Anonymous || jsonName == noJSON:
		return nil
	case f.Tag.Get(bodyTag) != "":
		if f.Type != reflect.TypeFor[io.Reader]() {
			return fmt.Errorf("%s has a body tag, so it must be an io.Reader", name)
		}
		s.upload = f.Index
		for kind := range strings.SplitSeq(f.Tag.Get(bodyTag), ",") {
			s.accept = append(s.accept, strings.TrimSpace(kind))
		}
		return nil
	case f.Anonymous && at < 0 && jsonName == "":
		return nil // its fields follow
	case at < 0 && jsonName == "":
		return fmt.Errorf("%s has no source: add a json, path, query, header or cookie tag, or register %s in RegisterInputs", name, f.Type)
	}
	if err := schema.CheckOtherRules(name, f.Tag); err != nil {
		return err
	}
	v := field{index: f.Index, name: jsonName, fallback: f.Tag.Get(defaultTag), value: doc.Field(f, s.name)}
	if f.Type.Kind() == reflect.Pointer && strings.Contains(options, omit) {
		v.value = v.value.NotNull() // nil already means that the client did not send it
	}
	if at < 0 {
		v.required = !strings.Contains(options, omit) && v.fallback == ""
		s.body = append(s.body, v)
		return nil
	}
	v.in, v.name = parameterTags[at], f.Tag.Get(parameterTags[at])
	v.required = v.in == inPath || f.Tag.Get(requiredTag) == "true"
	s.params = append(s.params, v)
	return nil
}

func (s *Shape) check(path string) error {
	names := map[string]bool{}
	for _, f := range append(slices.Clone(s.params), s.body...) {
		if names[f.name] {
			return fmt.Errorf("%s has two fields with the name %q", s.t, f.name)
		}
		names[f.name] = true
	}
	inThePath := map[string]bool{}
	for _, m := range pathNames.FindAllStringSubmatch(path, -1) {
		inThePath[m[1]] = true
		if !slices.ContainsFunc(s.params, func(f field) bool { return f.in == inPath && f.name == m[1] }) {
			return fmt.Errorf("the path has {%s}, and %s has no field with path:%q", m[1], s.t, m[1])
		}
	}
	for _, f := range s.params {
		if f.in == inPath && !inThePath[f.name] {
			return fmt.Errorf("%s has path:%q, and the path has no {%s}", s.t, f.name, f.name)
		}
	}
	if s.IsUpload() && len(s.body) > 0 {
		return fmt.Errorf("%s has a body tag and json tags. Send the other values as query or header", s.t)
	}
	return s.checkDefaults()
}

// Describe adds the input to the OpenAPI document.
func (s *Shape) Describe(o *schema.Operation) {
	o.Body, o.Upload = s.t, s.accept
	for _, f := range s.params {
		o.Parameters = append(o.Parameters, schema.Parameter{Name: f.name, In: f.in, Required: f.required, Value: f.value})
	}
	for _, f := range s.body {
		o.Properties = append(o.Properties, schema.Property{Name: f.name, Required: f.required, Value: f.value})
	}
}
