// Package schema gives a Go type its JSON schema, checks a value with it, and writes the OpenAPI document. No other package
// knows the library Huma.
package schema

import (
	"cmp"
	"encoding"
	stdjson "encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/bwees/gusset/apperr"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/validation"
)

const (
	refPrefix = "#/components/schemas/"
	// orNull at the end of a reference permits null in Value.Check. Huma cannot do this for a reference, and its messages for
	// anyOf do not name the wrong field. The anyOf for the document is in Extensions, and Document.JSON removes the reference.
	orNull = "?null"
)

// A list is never null in an output, so its schema must not permit null. JSON names have one spelling.
func init() { huma.DefaultArrayNullable, huma.ValidateStrictCasing = false, true }

// registry has the schemas with a name. The one of Huma has no place for enums, patch.Field and typed IDs.
type registry struct {
	schemas map[string]*huma.Schema
	types   map[string]reflect.Type
}

func newRegistry() *registry {
	return &registry{schemas: map[string]*huma.Schema{}, types: map[string]reflect.Type{}}
}

func (r *registry) Schema(t reflect.Type, allowRef bool, hint string) *huma.Schema {
	base, pointer := t, t.Kind() == reflect.Pointer
	if pointer {
		base = t.Elem()
	}
	if p, ok := reflect.TypeAssert[interface{ PatchedType() reflect.Type }](reflect.Zero(base)); ok {
		s := r.Schema(p.PatchedType(), true, hint)
		if s.Ref != "" && FixedValues(p.PatchedType().Elem()) == nil {
			panic(fmt.Errorf("%s: only a single value or a list can be set to null", base))
		}
		setNull(s, true)
		return s
	}
	if values := FixedValues(base); values != nil {
		enum := &huma.Schema{Type: huma.TypeString, Enum: values}
		if base.Kind() != reflect.String {
			enum.Type = huma.TypeInteger
		}
		enum.PrecomputeMessages()
		return r.name(base, hint, func() *huma.Schema { return enum })
	}
	if t.Kind() == reflect.Slice && FixedValues(t.Elem()) != nil { // Huma describes a list of a uint8 type as base64
		return &huma.Schema{Type: huma.TypeArray, Items: r.Schema(t.Elem(), true, hint)}
	}
	if isID(base) {
		return &huma.Schema{Type: huma.TypeString, Format: "uuid", Nullable: pointer}
	}
	if base.Kind() != reflect.Struct || base == reflect.TypeFor[time.Time]() || reflect.PointerTo(base).Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) {
		return huma.SchemaFromType(r, t)
	}
	ref := r.name(base, hint, func() *huma.Schema {
		if key, payloads := variants(base); key != nil {
			return r.union(base, key, payloads)
		}
		for f := range base.Fields() {
			if !f.IsExported() || f.Tag.Get(jsonTag) == "-" {
				continue
			}
			if err := CheckOtherRules(base.String()+"."+f.Name, f.Tag); err != nil {
				panic(err)
			}
		}
		return r.object(base)
	})
	if allowRef {
		return ref
	}
	return r.SchemaFromRef(ref.Ref)
}

// object describes a struct with its fields.
func (r *registry) object(t reflect.Type) *huma.Schema {
	s := huma.SchemaFromType(r, t)
	seen := map[string]bool{}
	types := []reflect.Type{t} // and then its embedded structs. The outer field hides an inner one with the same name
	for i := 0; i < len(types); i++ {
		for f := range types[i].Fields() {
			name, _, _ := strings.Cut(f.Tag.Get(jsonTag), ",")
			if f.Anonymous && name == "" {
				embedded := f.Type
				if embedded.Kind() == reflect.Pointer {
					embedded = embedded.Elem()
				}
				if embedded.Kind() == reflect.Struct && !slices.Contains(types, embedded) {
					types = append(types, embedded)
				}
				continue
			}
			name = cmp.Or(name, f.Name)
			if property := s.Properties[name]; property != nil && f.IsExported() && !seen[name] {
				seen[name] = true
				setNullOfPointer(property, f)
			}
		}
	}
	return s
}

// setNullOfPointer permits null for a pointer, except when the JSON does not have the field for nil.
func setNullOfPointer(s *huma.Schema, f reflect.StructField) {
	if f.Type.Kind() == reflect.Pointer && (s.Ref != "" || s.Type != "") { // a schema without a type permits each value
		setNull(s, !Omits(f))
	}
}

func setNull(s *huma.Schema, null bool) {
	if s.Ref == "" {
		s.Nullable = null
		return
	}
	s.Ref, s.Extensions = strings.TrimSuffix(s.Ref, orNull), nil
	if null {
		s.Extensions = map[string]any{"anyOf": []*huma.Schema{{Ref: s.Ref}, {Type: huma.TypeNull}}}
		s.Ref += orNull
	}
}

// Omits reports whether the JSON can be without the field, because of omitzero or omitempty.
func Omits(f reflect.StructField) bool {
	_, options, _ := strings.Cut(f.Tag.Get(jsonTag), ",")
	return strings.Contains(options, "omit")
}

// name stores the schema one time and returns a reference to it.
func (r *registry) name(t reflect.Type, hint string, build func() *huma.Schema) *huma.Schema {
	name := huma.DefaultSchemaNamer(t, hint)
	if t.Name() == "" { // nobody can rename it
		name = r.free(name, t)
	}
	return r.store(name, t, build)
}

func (r *registry) store(name string, t reflect.Type, build func() *huma.Schema) *huma.Schema {
	if other, ok := r.types[name]; ok && other != t {
		panic(fmt.Errorf("two types have the schema name %s: %s and %s. Rename one", name, other, t))
	} else if !ok {
		r.types[name], r.schemas[name] = t, &huma.Schema{} // a type can contain itself
		*r.schemas[name] = *build()
	}
	return &huma.Schema{Ref: refPrefix + name}
}

// free adds a number to a name that a different type has.
func (r *registry) free(name string, t reflect.Type) string {
	for n, numbered := 2, name; ; n++ {
		if other, used := r.types[numbered]; !used || other == t {
			return numbered
		}
		numbered = name + strconv.Itoa(n)
	}
}

func (r *registry) SchemaFromRef(ref string) *huma.Schema {
	name, null := strings.CutSuffix(ref[len(refPrefix):], orNull)
	s := *r.schemas[name]
	if !null || s.Nullable || s.Type == "" { // a schema without a type permits each value
		return r.schemas[name]
	}
	s.Not = &huma.Schema{Type: huma.TypeNull} // for Check. With Nullable, Huma also permits null for each field of the struct
	return &s
}

func (r *registry) TypeFromRef(ref string) reflect.Type { return r.types[ref[len(refPrefix):]] }
func (r *registry) Map() map[string]*huma.Schema        { return r.schemas }
func (r *registry) RegisterTypeAlias(_, _ reflect.Type) {}
func (r *registry) MarshalYAML() (any, error)           { return r.schemas, nil }

// Huma writes the document with the first version of the JSON package.
func (r *registry) MarshalJSON() ([]byte, error) { return stdjson.Marshal(r.schemas) }

// FixedValues calls the method Values of a string or integer type, such as func (Role) Values() []Role. It returns nil for each
// other type.
func FixedValues(t reflect.Type) []any {
	if zero := reflect.Zero(t); t.Kind() != reflect.String && !zero.CanInt() && !zero.CanUint() {
		return nil
	}
	m, ok := t.MethodByName("Values")
	if !ok || m.Type.NumIn() != 1 || m.Type.NumOut() != 1 || m.Type.Out(0) != reflect.SliceOf(t) {
		return nil
	}
	list := m.Func.Call([]reflect.Value{reflect.Zero(t)})[0]
	out := make([]any, 0, list.Len())
	for _, value := range list.Seq2() {
		switch {
		case value.CanInt():
			out = append(out, value.Int())
		case value.CanUint():
			out = append(out, value.Uint())
		default:
			out = append(out, value.String())
		}
	}
	return out
}

// isID finds a struct with an embedded uuid.UUID, such as a typed ID of the application.
func isID(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && t.NumField() == 1 && t.Field(0).Anonymous && t.Field(0).Type == reflect.TypeFor[uuid.UUID]()
}

// Value is the schema of one input field.
type Value struct {
	registry *registry
	schema   *huma.Schema
}

// Field reads the type and the tags of a field, such as minLength. owner is a part of the name for a type without one.
func (d *Document) Field(f reflect.StructField, owner string) Value {
	s := huma.SchemaFromField(d.registry, f, owner+f.Name)
	setNullOfPointer(s, f)
	return Value{d.registry, s}
}

// NotNull refuses null for a pointer.
func (v Value) NotNull() Value { setNull(v.schema, false); return v }

func (v Value) PermitsNull() bool {
	return v.schema.Nullable || strings.HasSuffix(v.schema.Ref, orNull)
}

// Check returns each mistake in value, which has the types of encoding/json. The messages never contain the value, because
// it can be a password.
func (v Value) Check(name string, value any) []apperr.Field {
	result, at := &huma.ValidateResult{}, huma.NewPathBuffer(nil, 0)
	at.Push(name)
	huma.Validate(v.registry, v.schema, at, huma.ModeWriteToServer, value, result)
	var out []apperr.Field
	for i := 0; i < len(result.Errors); i++ {
		detail, ok := errors.AsType[*huma.ErrorDetail](result.Errors[i])
		switch {
		case ok && detail.Message == validation.MsgExpectedNotMatchSchema:
			i++ // a null that a reference permits. The next error is the wrong type of the same null
		case ok:
			out = append(out, apperr.Field{Field: detail.Location, Message: detail.Message})
		}
	}
	return out
}
