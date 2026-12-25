package schema

import (
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

// The reference in the extension keeps the schema of the fixed values in the document.
const unionTypeExtension = "x-union-type"

var schemaName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// IsUnion reports whether a struct has the method Variants.
func IsUnion(t reflect.Type) bool {
	key, _ := variants(t)
	return key != nil
}

// variants calls the method Variants of a struct, such as func (Event) Variants() map[EventType]any. It returns a nil key for
// each other type.
func variants(t reflect.Type) (key reflect.Type, payloads map[string]any) {
	m, ok := t.MethodByName("Variants")
	if !ok || t.Kind() != reflect.Struct || m.Type.NumIn() != 1 || m.Type.NumOut() != 1 {
		return nil, nil
	}
	out := m.Type.Out(0)
	if out.Kind() != reflect.Map || out.Key().Kind() != reflect.String || out.Elem() != reflect.TypeFor[any]() {
		return nil, nil
	}
	payloads = map[string]any{}
	for value, payload := range m.Func.Call([]reflect.Value{reflect.Zero(t)})[0].Seq2() {
		payloads[value.String()] = payload.Interface()
	}
	return out.Key(), payloads
}

// union describes a struct with one variant for each payload. A request can have any value, because the variants are in
// Extensions, which Huma does not check: only the service knows what to do with the type of a newer client.
func (r *registry) union(t, key reflect.Type, payloads map[string]any) *huma.Schema {
	typeField := onlyField(t, "the type "+key.String(), func(f reflect.Type) bool { return f == key })
	payloadField := onlyField(t, "the type any or jsontext.Value", isPayload)
	plain := huma.SchemaFromType(r, t)
	if len(payloads) == 0 {
		panic(fmt.Errorf("%s.Variants is empty", t))
	}
	if !slices.Contains(plain.Required, typeField) { // omitzero never leaves out the type of a variant
		plain.Required = append(plain.Required, typeField)
	}

	refs, mapping := []*huma.Schema{}, map[string]string{}
	for _, value := range slices.Sorted(maps.Keys(payloads)) {
		if !schemaName.MatchString(value) {
			panic(fmt.Errorf("%s: the variant %q must have only letters, digits, dots, hyphens and underscores", t, value))
		}
		name := value + huma.DefaultSchemaNamer(t, "")
		variant := *plain
		variant.Properties = maps.Clone(plain.Properties)
		variant.Properties[typeField] = &huma.Schema{Type: huma.TypeString, Const: value}
		variant.Properties[payloadField] = r.payload(payloads[value], name+"Data")
		ref := r.store(name, t, func() *huma.Schema { return &variant })
		refs, mapping[value] = append(refs, ref), ref.Ref
	}
	return &huma.Schema{Extensions: map[string]any{
		"oneOf":            refs,
		"discriminator":    &huma.Discriminator{PropertyName: typeField, Mapping: mapping},
		unionTypeExtension: r.Schema(key, true, ""),
	}}
}

// payload promises nothing about a payload without fields, so that a later version can add some.
func (r *registry) payload(payload any, hint string) *huma.Schema {
	t := reflect.TypeOf(payload)
	if t == nil || t.Kind() == reflect.Struct && t.NumField() == 0 {
		return &huma.Schema{}
	}
	return r.Schema(t, true, hint)
}

func isPayload(t reflect.Type) bool {
	return t == reflect.TypeFor[any]() || t == reflect.TypeFor[jsontext.Value]() || t == reflect.TypeFor[json.RawMessage]()
}

// onlyField returns the JSON name of the one field with a type that fits.
func onlyField(t reflect.Type, want string, fits func(reflect.Type) bool) string {
	var names []string
	for f := range t.Fields() {
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); fits(f.Type) && name != "" && name != "-" {
			names = append(names, name)
		}
	}
	if len(names) != 1 {
		panic(fmt.Errorf("%s has the method Variants, so it needs exactly one field with a json tag and %s", t, want))
	}
	return names[0]
}
