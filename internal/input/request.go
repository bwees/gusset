package input

import (
	"bytes"
	"context"
	"encoding"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	"github.com/bwees/gusset/internal/schema"
)

// NewRequest is the opposite of Read: it makes the request that a handler reads as input. The test kit uses it.
func NewRequest(ctx context.Context, method, path string, input any) (*http.Request, error) {
	query, header := url.Values{}, http.Header{}
	fields := map[string]any{}
	var body io.Reader
	v := reflect.ValueOf(input)
	if v.Kind() != reflect.Struct {
		return nil, fmt.Errorf("the input %T must be a struct", input)
	}
	for _, f := range reflect.VisibleFields(v.Type()) {
		value, err := v.FieldByIndexErr(f.Index)
		if err != nil || !f.IsExported() {
			continue
		}
		zero := value.IsZero()
		switch {
		case f.Tag.Get(inPath) != "":
			path = strings.ReplaceAll(path, "{"+f.Tag.Get(inPath)+"}", url.PathEscape(text(value)))
		case f.Tag.Get(inQuery) != "" && !zero:
			if value.Kind() != reflect.Slice {
				query.Set(f.Tag.Get(inQuery), text(value))
				continue
			}
			for i := range value.Len() {
				query.Add(f.Tag.Get(inQuery), text(value.Index(i)))
			}
		case f.Tag.Get(inHeader) != "" && !zero:
			header.Set(f.Tag.Get(inHeader), text(value))
		case f.Tag.Get(inCookie) != "" && !zero:
			header.Add("Cookie", (&http.Cookie{Name: f.Tag.Get(inCookie), Value: text(value)}).String())
		case f.Tag.Get(bodyTag) != "" && !zero:
			body = value.Interface().(io.Reader)
		case f.Tag.Get(jsonTag) != "":
			name, _, _ := strings.Cut(f.Tag.Get(jsonTag), ",")
			if name != noJSON && (!zero || !schema.Omits(f)) {
				fields[name] = value.Interface()
			}
		}
	}
	if len(fields) > 0 {
		content, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(content)
		header.Set("Content-Type", JSON)
	}
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	r, err := http.NewRequestWithContext(ctx, method, path, body)
	if err == nil {
		r.Header = header
	}
	return r, err
}

func text(v reflect.Value) string {
	if m, ok := reflect.TypeAssert[encoding.TextMarshaler](v); ok {
		if b, err := m.MarshalText(); err == nil {
			return string(b)
		}
	}
	if v.Kind() == reflect.Pointer {
		return text(v.Elem())
	}
	return fmt.Sprint(v.Interface())
}
