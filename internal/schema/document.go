package schema

import (
	stdjson "encoding/json"
	"encoding/json/jsontext"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"

	"github.com/danielgtaylor/huma/v2"
)

const (
	openAPIVersion = "3.1.0"

	jsonTag = "json"

	jsonContent    = "application/json"
	problemContent = "application/problem+json"

	permissionExtension = "x-permission"
	liveExtension       = "x-live-events"
	liveSchema          = "LiveEvents"
)

var refOrNull = regexp.MustCompile(`"\$ref":"([^"]+)` + regexp.QuoteMeta(orNull) + `"`)

// Document is the OpenAPI document of an application.
type Document struct {
	api      *huma.OpenAPI
	registry *registry
}

func NewDocument(title, version string) *Document {
	r := newRegistry()
	return &Document{&huma.OpenAPI{
		OpenAPI: openAPIVersion, Info: &huma.Info{Title: title, Version: version},
		Components: &huma.Components{Schemas: r, SecuritySchemes: map[string]*huma.SecurityScheme{}}, Extensions: map[string]any{},
	}, r}
}

// JSON returns the document with line ends.
func (d *Document) JSON() ([]byte, error) {
	raw, err := stdjson.Marshal(d.api)
	if err != nil {
		return nil, err
	}
	raw = refOrNull.ReplaceAll(raw, []byte(`"anyOf":[{"$$ref":"$1"},{"type":"null"}]`))
	return jsontext.AppendFormat(nil, raw, jsontext.Multiline(true), jsontext.WithIndent("  "))
}

// Security says how a client signs in.
type Security struct{ Type, Scheme, In, Name string }

// AddSecurity adds a way to sign in.
func (d *Document) AddSecurity(name string, s Security) {
	d.api.Components.SecuritySchemes[name] = &huma.SecurityScheme{Type: s.Type, Scheme: s.Scheme, In: s.In, Name: s.Name}
}

// Parameter is a value in the path, the query, a header or a cookie.
type Parameter struct {
	Name, In string
	Required bool
	Value    Value
}

// Property is a field of the JSON body.
type Property struct {
	Name     string
	Required bool
	Value    Value
}

// Operation is one route.
type Operation struct {
	Method, Path string
	ID, Tag      string
	Summary      string
	Deprecated   bool
	Parameters   []Parameter
	// Body is the type with the properties of the JSON body.
	Body       reflect.Type
	Properties []Property
	// Upload has the content types of a raw body.
	Upload []string
	// Output is nil for an answer without a body, and for a file. For JSON lines, it is the type of one line.
	Output reflect.Type
	// Content is the content type of the answer.
	Content  string
	Statuses []int
	// Problem is the type of each error.
	Problem    reflect.Type
	Security   []string
	Permission string
}

// Add adds a route. It panics for a tag that is not correct, as Huma does.
func (d *Document) Add(o Operation) {
	op := &huma.Operation{
		Method: o.Method, Path: o.Path, OperationID: o.ID, Tags: []string{o.Tag}, Summary: o.Summary, Deprecated: o.Deprecated,
		Responses: map[string]*huma.Response{}, Extensions: map[string]any{}, Security: []map[string][]string{},
	}
	for _, p := range o.Parameters {
		op.Parameters = append(op.Parameters, &huma.Param{Name: p.Name, In: p.In, Required: p.Required, Schema: p.Value.schema})
	}
	op.RequestBody = d.body(o)
	for _, status := range o.Statuses {
		op.Responses[strconv.Itoa(status)] = d.answer(o, status)
	}
	op.Responses["default"] = &huma.Response{Description: "Error", Content: map[string]*huma.MediaType{problemContent: {Schema: d.registry.Schema(o.Problem, true, "")}}}
	for _, name := range o.Security {
		op.Security = append(op.Security, map[string][]string{name: {}})
	}
	if o.Permission != "" {
		op.Extensions[permissionExtension] = o.Permission
	}
	d.api.AddOperation(op)
}

func (d *Document) body(o Operation) *huma.RequestBody {
	switch {
	case len(o.Upload) > 0:
		body := &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{}}
		for _, kind := range o.Upload {
			body.Content[kind] = &huma.MediaType{Schema: binary()}
		}
		return body
	case len(o.Properties) > 0:
		s := d.registry.name(o.Body, o.ID+"Request", func() *huma.Schema {
			s := &huma.Schema{Type: huma.TypeObject, Properties: map[string]*huma.Schema{}, AdditionalProperties: false}
			for _, p := range o.Properties {
				s.Properties[p.Name] = p.Value.schema
				if p.Required {
					s.Required = append(s.Required, p.Name)
				}
			}
			return s
		})
		required := slices.ContainsFunc(o.Properties, func(p Property) bool { return p.Required })
		return &huma.RequestBody{Required: required, Content: map[string]*huma.MediaType{jsonContent: {Schema: s}}}
	}
	return nil
}

func (d *Document) answer(o Operation, status int) *huma.Response {
	r := &huma.Response{Description: http.StatusText(status)}
	switch {
	case o.Output != nil:
		r.Content = map[string]*huma.MediaType{o.Content: {Schema: d.registry.Schema(o.Output, true, o.ID+"Response")}}
	case o.Content != "":
		r.Content = map[string]*huma.MediaType{o.Content: {Schema: binary()}}
	}
	return r
}

func binary() *huma.Schema { return &huma.Schema{Type: huma.TypeString, Format: "binary"} }

// AddLive adds one schema with a property for each live event. The reference in the extension keeps it in the document.
func (d *Document) AddLive(events map[string]reflect.Type) {
	if len(events) == 0 {
		return
	}
	s := &huma.Schema{Type: huma.TypeObject, Properties: map[string]*huma.Schema{}, Required: slices.Sorted(maps.Keys(events))}
	for name, t := range events {
		s.Properties[name] = d.registry.Schema(t, true, name)
	}
	d.registry.schemas[liveSchema] = s
	d.api.Extensions[liveExtension] = map[string]string{"$ref": refPrefix + liveSchema}
}
