package input

import (
	"encoding"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/bwees/gusset/apperr"
)

const uploadTimeout = 60 * time.Second // without one byte

// ErrJSON is a body that is not JSON.
var ErrJSON = errors.New("the body is not valid JSON")

// ContentTypeError is a body with a wrong Content-Type.
type ContentTypeError struct{ Want string }

func (e *ContentTypeError) Error() string { return "the body must be " + e.Want }

// Read fills target, a pointer to the struct. user is nil when nobody is signed in. A body with more than maxBody bytes is an
// *http.MaxBytesError.
func (s *Shape) Read(w http.ResponseWriter, r *http.Request, user any, maxBody int64, timeout time.Duration, target any) error {
	v := reflect.ValueOf(target).Elem()
	s.setUser(v, user)
	for _, f := range s.resolvers {
		found, err := f.resolve(r.Context(), r)
		if err != nil {
			return err
		}
		v.FieldByIndex(f.index).Set(reflect.ValueOf(found))
	}
	wrong := &mistakes{}
	query := r.URL.Query()
	for _, f := range s.params {
		wrong.readParameter(v.FieldByIndex(f.index), f, f.texts(r, query))
	}
	if s.IsUpload() {
		if !accepts(s.accept, r.Header.Get("Content-Type")) {
			return &ContentTypeError{strings.Join(s.accept, ", ")}
		}
		body := http.MaxBytesReader(w, r.Body, maxBody)
		v.FieldByIndex(s.upload).Set(reflect.ValueOf(&upload{body, http.NewResponseController(w)}))
	}
	if len(s.body) > 0 {
		raw, err := readBody(w, r, maxBody, timeout)
		if err != nil {
			return err
		}
		if err := s.readJSON(raw, v, wrong); err != nil {
			return err
		}
	}
	if len(wrong.fields) > 0 {
		return &apperr.Error{Kind: apperr.KindInvalid, Message: "the input is not valid", Fields: wrong.fields}
	}
	if checked, ok := target.(interface{ Validate() error }); ok {
		return checked.Validate()
	}
	return nil
}

func (s *Shape) setUser(v reflect.Value, user any) {
	if !s.HasUser || user == nil {
		return
	}
	field := v.FieldByIndex(s.user)
	if s.UserOptional {
		field.Set(reflect.New(field.Type().Elem()))
		field = field.Elem()
	}
	field.Set(reflect.ValueOf(user))
}

// readBody returns an empty object for a request without a body.
func readBody(w http.ResponseWriter, r *http.Request, maxBody int64, timeout time.Duration) ([]byte, error) {
	deadline := http.NewResponseController(w)
	_ = deadline.SetReadDeadline(time.Now().Add(timeout))
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		return nil, err
	}
	_ = deadline.SetReadDeadline(time.Time{}) // a later timeout looks like a client that went away
	if len(raw) == 0 {
		return []byte("{}"), nil
	}
	if !accepts([]string{JSON}, r.Header.Get("Content-Type")) {
		return nil, &ContentTypeError{JSON}
	}
	return raw, nil
}

// readJSON checks all fields before it fills one, because the JSON package stops at the first mistake.
func (s *Shape) readJSON(raw []byte, v reflect.Value, wrong *mistakes) error {
	var sent map[string]any
	if err := json.Unmarshal(raw, &sent); err != nil {
		return ErrJSON
	}
	known := map[string]bool{}
	for _, f := range s.body {
		known[f.name] = true
		value, ok := sent[f.name]
		switch {
		case !ok && f.required:
			wrong.add(f.name, "is required")
		case !ok && f.fallback != "":
			_ = parse(f.fallback, v.FieldByIndex(f.index)) // Inspect accepted it
		case ok && value == nil && !f.value.PermitsNull():
			wrong.add(f.name, "must not be null")
		case ok:
			wrong.fields = append(wrong.fields, f.value.Check(f.name, value)...)
		}
	}
	for name := range sent {
		if !known[name] {
			wrong.add(name, "is not a known field")
		}
	}
	if len(wrong.fields) > 0 {
		slices.SortStableFunc(wrong.fields, func(a, b apperr.Field) int { return strings.Compare(a.Field, b.Field) })
		return nil
	}
	if err := json.Unmarshal(raw, v.Addr().Interface()); err != nil {
		semantic, ok := errors.AsType[*json.SemanticError](err)
		if !ok {
			return ErrJSON
		}
		wrong.add(strings.ReplaceAll(strings.TrimPrefix(string(semantic.JSONPointer), "/"), "/", "."), wrongValue)
	}
	return nil
}

func (f field) texts(r *http.Request, query map[string][]string) []string {
	switch f.in {
	case inPath:
		return []string{r.PathValue(f.name)}
	case inQuery:
		return query[f.name]
	case inHeader:
		return r.Header.Values(f.name)
	default:
		var out []string
		for _, c := range r.CookiesNamed(f.name) {
			out = append(out, c.Value)
		}
		return out
	}
}

const wrongValue = "has a wrong value"

type mistakes struct{ fields []apperr.Field }

func (m *mistakes) add(field, message string) {
	m.fields = append(m.fields, apperr.Field{Field: field, Message: message})
}

func (m *mistakes) readParameter(into reflect.Value, f field, texts []string) {
	if len(texts) == 0 && f.fallback != "" {
		texts = []string{f.fallback}
	}
	if len(texts) == 0 {
		if f.required {
			m.add(f.name, "is required")
		}
		return
	}
	if isList(into) {
		into.Set(reflect.MakeSlice(into.Type(), len(texts), len(texts)))
		for i, text := range texts {
			if parse(text, into.Index(i)) != nil {
				m.add(f.name, wrongValue)
				return
			}
		}
	} else if parse(texts[0], into) != nil {
		m.add(f.name, wrongValue)
		return
	}
	var value any // as a JSON body has it
	encoded, _ := json.Marshal(into.Interface())
	_ = json.Unmarshal(encoded, &value)
	m.fields = append(m.fields, f.value.Check(f.name, value)...)
}

func isList(v reflect.Value) bool {
	return v.Kind() == reflect.Slice && !v.Addr().Type().Implements(reflect.TypeFor[encoding.TextUnmarshaler]())
}

// parse reads the text of a parameter or of a default.
func parse(text string, into reflect.Value) error {
	if into.Kind() == reflect.Pointer {
		into.Set(reflect.New(into.Type().Elem()))
		into = into.Elem()
	}
	if u, ok := reflect.TypeAssert[encoding.TextUnmarshaler](into.Addr()); ok {
		return u.UnmarshalText([]byte(text))
	}
	if into.Kind() == reflect.String {
		into.SetString(text)
		return nil
	}
	return json.Unmarshal([]byte(text), into.Addr().Interface())
}

const anyContent = "*/*"

func accepts(patterns []string, contentType string) bool {
	if slices.Contains(patterns, anyContent) {
		return true
	}
	got, _, err := mime.ParseMediaType(contentType)
	return err == nil && slices.ContainsFunc(patterns, func(p string) bool {
		ok, _ := path.Match(p, got)
		return ok
	})
}

// upload permits an upload of any duration while bytes arrive.
type upload struct {
	io.Reader
	deadline *http.ResponseController
}

func (u *upload) Read(p []byte) (int, error) {
	_ = u.deadline.SetReadDeadline(time.Now().Add(uploadTimeout))
	n, err := u.Reader.Read(p)
	if !errors.Is(err, os.ErrDeadlineExceeded) { // net/http tries to read the rest again
		_ = u.deadline.SetReadDeadline(time.Time{})
	}
	return n, err
}

// checkDefaults finds a default that its field does not accept.
func (s *Shape) checkDefaults() error {
	v := reflect.New(s.t).Elem()
	for _, f := range append(slices.Clone(s.params), s.body...) {
		if f.fallback == "" {
			continue
		}
		into := v.FieldByIndex(f.index)
		if isList(into) {
			into = reflect.New(into.Type().Elem()).Elem()
		}
		if err := parse(f.fallback, into); err != nil {
			return fmt.Errorf("%s: the default %q of %q has a wrong value", s.t, f.fallback, f.name)
		}
	}
	return nil
}
