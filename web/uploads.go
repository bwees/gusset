package web

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/schema"
	"github.com/bwees/gusset/internal/uploads"
)

const (
	partsPath = "/parts/" // a download can have the address /files/{name}, and also needs HEAD
	uploadID  = "upload"
)

// Uploads receives large files in parts from a client of the protocol tus. It needs uploads.Module.
//
// start runs before the first byte, and decides if the client can send the file. gusset keeps its result with the upload, as JSON.
// save gets this result and the path of the complete file, and moves the file. After an error that is not from apperr, or a crash,
// save runs again. cancel runs instead of save when nobody finishes the upload. It can be nil.
//
// From the route, it uses Access, RateLimit, Timeout and Root, and MaxBody for the complete file. It is not in the OpenAPI document.
func (r *Router) Uploads[In, T any](path string, start func(context.Context, In) (T, error), save func(ctx context.Context, item T, path string) error, cancel func(ctx context.Context, item T) error, route Route) {
	if cancel == nil {
		cancel = func(context.Context, T) error { return nil }
	}
	begin := func(req *http.Request, read func(any) error) (any, error) {
		var in In
		if err := read(&in); err != nil {
			return nil, err
		}
		return start(req.Context(), in)
	}
	err := r.addUploads(path, reflect.TypeFor[In](), begin, uploads.Route{
		Save: func(ctx context.Context, raw []byte, file string) error {
			return withItem(raw, func(item T) error { return save(ctx, item, file) })
		},
		Cancel: func(ctx context.Context, raw []byte) error {
			return withItem(raw, func(item T) error { return cancel(ctx, item) })
		},
	}, route)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("uploads %s: %w", path, err))
	}
}

func withItem[T any](raw []byte, fn func(T) error) error {
	var item T
	if err := json.Unmarshal(raw, &item); err != nil {
		return err
	}
	return fn(item)
}

func (r *Router) addUploads(path string, in reflect.Type, start func(*http.Request, func(any) error) (any, error), methods uploads.Route, route Route) (err error) {
	defer func() { // the mux panics for a wrong pattern
		if v := recover(); v != nil {
			err = fmt.Errorf("%v", v)
		}
	}()
	address, err := r.check(path, route)
	if err != nil {
		return err
	}
	used := Route{Access: route.Access, RateLimit: route.RateLimit, MaxBody: route.MaxBody, Timeout: route.Timeout, Root: route.Root}
	if !reflect.DeepEqual(used, route) {
		return errors.New("a route with uploads has only Access, RateLimit, MaxBody, Timeout and Root")
	}
	if route.MaxBody == 0 {
		return errors.New("a route with an upload needs MaxBody in web.Route")
	}
	shape, err := r.inspect(in, "", path, route.Access, schema.NewDocument("", ""))
	if err != nil {
		return err
	}
	if shape.HasBody() {
		return fmt.Errorf("%s has a json or a body tag, and the start of an upload has no body. Send the values as query or header", in)
	}
	r.uploads[address] = methods
	create := func(req *http.Request, read func(any) error) (any, error) {
		size, err := sizeOf(req, route.MaxBody)
		if err != nil {
			return nil, err
		}
		item, err := start(req, read)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		id, err := r.engine.Create(req.Context(), address, size, raw)
		header := http.Header{"Location": {req.URL.EscapedPath() + partsPath + id}, "Tus-Resumable": {"1.0.0"}}
		return Response[gusset.None]{Header: header}, err
	}
	r.mux.Handle("POST "+address, &routeHandler{
		pattern: address, route: route, endpoint: endpoint{call: create}, shape: shape, statuses: []int{http.StatusCreated},
		inputs: r.inputs, limiter: newLimiter(route.RateLimit, r.clock),
	})
	part := &plainHandler{pattern: address + partsPath + "{" + uploadID + "}", route: Route{Access: route.Access}, inputs: r.inputs}
	part.handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if err := r.engine.Serve(w, req, address, req.PathValue(uploadID)); err != nil {
			fail(w, req, err)
		}
	})
	for _, method := range []string{http.MethodHead, http.MethodPatch, http.MethodDelete, http.MethodPost} { // POST is for an old proxy
		r.mux.Handle(method+" "+part.pattern, part)
	}
	return nil
}

// sizeOf refuses a file that is too large before its first byte.
func sizeOf(r *http.Request, largest int64) (int64, error) {
	size, err := strconv.ParseInt(r.Header.Get("Upload-Length"), 10, 64)
	if err != nil || size < 0 {
		return 0, apperr.InvalidField("Upload-Length", "must be the size of the file in bytes")
	}
	if size > largest {
		return 0, errBodySize.with("the file has more than %d bytes", largest)
	}
	return size, nil
}

func (r *Router) bindUploads() error {
	if len(r.uploads) > 0 && r.engine == nil {
		return errors.New("r.Uploads needs uploads.Module. Add it to the modules")
	}
	for address, methods := range r.uploads {
		r.engine.Bind(address, methods)
	}
	return nil
}
