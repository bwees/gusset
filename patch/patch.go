// Package patch has the type for a field that a request can leave out, set to null, or set to a value.
package patch

import (
	"encoding/json/v2"
	"reflect"
)

// Field is zero when the request does not have the field. Use it with the JSON option omitzero.
type Field[T any] struct {
	Set bool
	// Value is nil when the request has null.
	Value *T
}

func Set[T any](v T) Field[T] { return Field[T]{Set: true, Value: &v} }
func Null[T any]() Field[T]   { return Field[T]{Set: true} }

func (f *Field[T]) UnmarshalJSON(data []byte) error {
	f.Set, f.Value = true, nil
	return json.Unmarshal(data, &f.Value)
}

func (f Field[T]) MarshalJSON() ([]byte, error) { return json.Marshal(f.Value) }

// PatchedType is for the schema of the field.
func (Field[T]) PatchedType() reflect.Type { return reflect.TypeFor[*T]() }
