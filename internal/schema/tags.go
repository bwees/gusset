package schema

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2/validation"
)

const minimum, maximum = "minimum", "maximum"

var checks = []string{minimum, maximum, "multipleOf", "minLength", "maxLength", "pattern", "format", "minItems", "maxItems", "uniqueItems"}

// otherRules are the tags for rules in other libraries.
var otherRules = []string{"validate", "valid", "binding", "min", "max"}

// FindOtherRule returns an error for an input field with a rule that gusset does not read, also in the structs of its type.
func FindOtherRule(owner reflect.Type, f reflect.StructField) error {
	return findOtherRule(owner, f, map[reflect.Type]bool{})
}

func findOtherRule(owner reflect.Type, f reflect.StructField, seen map[reflect.Type]bool) error {
	for _, tag := range otherRules {
		if _, found := f.Tag.Lookup(tag); found {
			return fmt.Errorf("%s.%s has the tag %q, and gusset does not read it. Use %s", owner, f.Name, tag, rulesFor(f.Type))
		}
	}
	return findBelow(f.Type, seen)
}

func findBelow(t reflect.Type, seen map[reflect.Type]bool) error {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return findBelow(t.Elem(), seen)
	case reflect.Struct:
	default:
		return nil
	}
	if seen[t] {
		return nil
	}
	seen[t] = true
	for f := range t.Fields() {
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name == "-" || !f.IsExported() && !f.Anonymous {
			continue
		}
		if err := findOtherRule(t, f, seen); err != nil {
			return err
		}
	}
	_, payloads := variants(t)
	for _, name := range slices.Sorted(maps.Keys(payloads)) {
		if payload := reflect.TypeOf(payloads[name]); payload != nil {
			if err := findBelow(payload, seen); err != nil {
				return err
			}
		}
	}
	return nil
}

// rulesFor names the tags of gusset for a type.
func rulesFor(t reflect.Type) string {
	if p, ok := reflect.TypeAssert[patched](reflect.Zero(t)); ok {
		t = p.PatchedType()
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch zero := reflect.Zero(t); {
	case t.Kind() == reflect.String:
		return "minLength or maxLength"
	case zero.CanInt() || zero.CanUint() || zero.CanFloat():
		return "minimum or maximum"
	case t.Kind() == reflect.Slice && t.Elem().Kind() != reflect.Uint8: // JSON has bytes as text
		return "minItems or maxItems"
	}
	return "the method Validate of the input"
}

// CheckTags checks a value that does not come from a request, such as an environment variable, with the tags of an input. It
// panics for a wrong tag.
func CheckTags(f reflect.StructField, v reflect.Value) []string {
	single := f.Type
	if single.Kind() == reflect.Slice {
		single = single.Elem()
	}
	hasCheck := slices.ContainsFunc(checks, func(tag string) bool { return f.Tag.Get(tag) != "" })
	if !hasCheck && FixedValues(single) == nil {
		return nil
	}
	plain := v.Interface()
	if d, ok := plain.(time.Duration); ok {
		return checkDuration(f.Tag, d)
	}
	if single.Kind() == reflect.String { // the JSON of a secret is not its value
		if v.Kind() == reflect.Slice {
			texts := make([]string, v.Len())
			for i := range texts {
				texts[i] = v.Index(i).String()
			}
			plain = texts
		} else {
			plain = v.String()
		}
	}
	var decoded any // as a JSON body has it
	raw, err := json.Marshal(plain)
	if err == nil {
		err = json.Unmarshal(raw, &decoded)
	}
	if err != nil {
		panic(err)
	}
	var messages []string
	for _, wrong := range NewDocument("", "").Field(f, "").Check("", decoded) {
		messages = append(messages, wrong.Message)
	}
	return messages
}

// checkDuration has limits such as minimum:"1s", which JSON does not know.
func checkDuration(tag reflect.StructTag, d time.Duration) []string {
	var messages []string
	for name, check := range map[string]struct {
		text  string
		wrong func(limit time.Duration) bool
	}{
		minimum: {validation.MsgExpectedMinimumNumber, func(limit time.Duration) bool { return d < limit }},
		maximum: {validation.MsgExpectedMaximumNumber, func(limit time.Duration) bool { return d > limit }},
	} {
		text := tag.Get(name)
		if text == "" {
			continue
		}
		limit, err := time.ParseDuration(text)
		if err != nil {
			panic(fmt.Errorf("the tag %s:%q is not a duration", name, text))
		}
		if check.wrong(limit) {
			messages = append(messages, message(check.text, text))
		}
	}
	return messages
}
