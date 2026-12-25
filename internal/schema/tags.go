package schema

import (
	"encoding/json/v2"
	"fmt"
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

// refuseOtherRules panics for a rule that would have no effect.
func refuseOtherRules(owner string, f reflect.StructField) {
	if !f.IsExported() || f.Tag.Get("json") == "-" {
		return
	}
	for _, tag := range otherRules {
		if _, found := f.Tag.Lookup(tag); found {
			panic(fmt.Errorf("%s has the tag %q, and gusset does not read it. Use a tag such as minLength or minimum", strings.TrimPrefix(owner+"."+f.Name, "."), tag))
		}
	}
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
