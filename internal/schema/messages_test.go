package schema

import (
	"reflect"
	"testing"
)

func TestMessages(t *testing.T) {
	type input struct {
		Title string   `minLength:"1"`
		Tags  []string `minItems:"2"`
		Size  int64    `maximum:"5000000000"`
		Site  string   `format:"uri"`
	}
	in := reflect.TypeFor[input]()
	for i, test := range []struct {
		value any
		want  string
	}{
		{"", "must have at least 1 character"},
		{[]any{"a"}, "must have at least 2 items"},
		{6e9, "must be at most 5000000000"},
		{"https://ann:password@%", "must be a URL"},
	} {
		got := NewDocument("", "").Field(in.Field(i), "").Check("field", test.value)
		if len(got) != 1 || got[0].Message != test.want {
			t.Errorf("got %v, want %s", got, test.want)
		}
	}
}
