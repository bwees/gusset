package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/funcname"
	"github.com/bwees/gusset/internal/input"
	"github.com/bwees/gusset/internal/schema"
	"github.com/bwees/gusset/internal/uploads"
)

const (
	defaultTimeout = 60 * time.Second
	defaultMaxBody = 10 << 20
)

// Router connects methods of the application to paths. A component gets it in RegisterRoutes.
type Router struct {
	document    *schema.Document
	inputs      *Inputs
	live        *endpoints
	clock       *clock.Clock
	readTimeout time.Duration
	mux         *http.ServeMux
	files       fs.FS             // of the web application
	webApp      *webApp           // after the start of the server
	tag         string            // of the component that registers now
	operations  map[string]string // the route of each operation ID
	errs        []error
	uploads     map[string]uploads.Route // by address
	engine      uploads.Engine
}

// Route has the options of one route. Only Access is necessary.
type Route struct {
	// Access says who can use the route: Public, SignedIn or Needs.
	Access Access
	// ID is the name of the function in a generated client. The default for ProjectService.List is projectList.
	ID         string
	Summary    string
	Deprecated bool
	// Status is the status of a success. Also has the other ones that web.Response can set.
	Status int
	Also   []int
	// MaxBody is the largest body in bytes. An upload must set it.
	MaxBody int64
	// Timeout ends the ctx of the handler. The default is one minute, and none for an upload and a Stream.
	Timeout time.Duration
	// RateLimit protects the route from a client that sends too many requests, for example wrong passwords.
	RateLimit RateLimit
	// Root serves the path as it is, without /api. It is for an address that a person gets, such as /s/{token}.
	Root bool
}

// address is the complete path of a typed route.
func (r Route) address(path string) (string, error) {
	if !r.Root {
		return apiPrefix + path, nil
	}
	for _, own := range []string{apiPrefix, livezPath, readyzPath} {
		if path == own || strings.HasPrefix(path, own+"/") {
			return "", fmt.Errorf("a route with Root cannot begin with %s", own)
		}
	}
	return path, nil
}

func (r *Router) Get[In, Out any](path string, fn func(context.Context, In) (Out, error), route Route) {
	r.add(http.MethodGet, path, http.StatusOK, endpointOf(fn), route)
}

func (r *Router) Post[In, Out any](path string, fn func(context.Context, In) (Out, error), route Route) {
	r.add(http.MethodPost, path, http.StatusCreated, endpointOf(fn), route)
}

func (r *Router) Put[In, Out any](path string, fn func(context.Context, In) (Out, error), route Route) {
	r.add(http.MethodPut, path, http.StatusOK, endpointOf(fn), route)
}

func (r *Router) Patch[In, Out any](path string, fn func(context.Context, In) (Out, error), route Route) {
	r.add(http.MethodPatch, path, http.StatusOK, endpointOf(fn), route)
}

func (r *Router) Delete[In, Out any](path string, fn func(context.Context, In) (Out, error), route Route) {
	r.add(http.MethodDelete, path, http.StatusOK, endpointOf(fn), route)
}

// Handle binds a normal http.Handler, for a protocol that the other methods do not have, such as a WebSocket or an upload in
// parts. pattern is the one of http.ServeMux with the complete path, such as "GET /files/{name}" or "/api/uploads/". From the
// route, it uses Access, RateLimit, MaxBody and Timeout, and it has no default for them. It is not in the OpenAPI document.
func (r *Router) Handle(pattern string, handler http.Handler, route Route) {
	if err := r.tryHandle(pattern, handler, route); err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s: %w", pattern, err))
	}
}

func (r *Router) tryHandle(pattern string, handler http.Handler, route Route) (err error) {
	defer func() { // the mux panics for a wrong pattern
		if v := recover(); v != nil {
			err = fmt.Errorf("%v", v)
		}
	}()
	if err := errors.Join(r.inputs.checkAccess(route.Access), route.RateLimit.check()); err != nil {
		return err
	}
	used := Route{Access: route.Access, RateLimit: route.RateLimit, MaxBody: route.MaxBody, Timeout: route.Timeout}
	if !reflect.DeepEqual(used, route) {
		return errors.New("a route with an http.Handler has only Access, RateLimit, MaxBody and Timeout")
	}
	_, path, found := strings.Cut(pattern, " ")
	if !found {
		path = pattern
	}
	r.mux.Handle(pattern, &plainHandler{pattern: path, route: route, handler: handler, inputs: r.inputs, limiter: newLimiter(route.RateLimit, r.clock)})
	return nil
}

// WebApp serves a single page application for each path that is not below /api. Everybody can read it. gusset reads the files
// at the start of the server, so a command does not need them.
func (r *Router) WebApp(files fs.FS) { r.files = files }

// endpoint is a method of the application without its type parameters.
type endpoint struct {
	name    string
	in, out reflect.Type
	// call reads the input with read, and calls the method.
	call func(r *http.Request, read func(target any) error) (any, error)
}

func endpointOf[In, Out any](fn func(context.Context, In) (Out, error)) endpoint {
	return endpoint{funcname.Of(fn), reflect.TypeFor[In](), reflect.TypeFor[Out](), func(r *http.Request, read func(any) error) (any, error) {
		var in In
		if err := read(&in); err != nil {
			return nil, err
		}
		return fn(r.Context(), in)
	}}
}

func (r *Router) add(method, path string, status int, e endpoint, route Route) {
	if err := r.tryAdd(method, path, status, e, route); err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s %s: %w", method, path, err))
	}
}

func (r *Router) tryAdd(method, path string, status int, e endpoint, route Route) (err error) {
	defer func() { // Huma and the mux panic for a wrong tag or pattern
		if v := recover(); v != nil {
			err = fmt.Errorf("%v", v)
		}
	}()
	address, err := r.check(path, route)
	if err != nil {
		return err
	}
	id, errID := r.operationID(method+" "+path, e.name, route.ID)
	shape, err := r.inspect(e.in, id+"Request", path, route.Access, r.document)
	if err != nil {
		return err
	}
	if shape.IsUpload() && route.MaxBody == 0 {
		return errors.New("a route with an upload needs MaxBody in web.Route")
	}
	body := bodyOf(e.out)
	if body.kind == noBody {
		status = http.StatusNoContent
	}
	if !shape.IsUpload() && body.kind != streamBody {
		route.Timeout = cmp.Or(route.Timeout, defaultTimeout)
	}
	route.MaxBody = cmp.Or(route.MaxBody, defaultMaxBody)
	statuses := append([]int{cmp.Or(route.Status, status)}, route.Also...)
	if errID != nil {
		return errID
	}
	o := schema.Operation{
		Method: method, Path: documented.Replace(address), ID: id, Tag: r.tag, Summary: route.Summary, Deprecated: route.Deprecated,
		Output: body.json, Content: body.content, Statuses: statuses, Problem: reflect.TypeFor[Problem](),
		Security: r.inputs.securityOf(route.Access, shape.Resolved), Permission: route.Access.permission,
	}
	shape.Describe(&o)
	r.document.Add(o)
	r.mux.Handle(method+" "+address, &routeHandler{
		pattern: address, route: route, endpoint: e, shape: shape, statuses: statuses, inputs: r.inputs, limiter: newLimiter(route.RateLimit, r.clock), readTimeout: r.readTimeout,
	})
	return nil
}

func (r *Router) check(path string, route Route) (address string, err error) {
	address, err = route.address(path)
	return address, errors.Join(r.inputs.checkAccess(route.Access), route.RateLimit.check(), err)
}

func (r *Router) inspect(in reflect.Type, name, path string, access Access, document *schema.Document) (*input.Shape, error) {
	shape, err := input.Inspect(in, name, path, r.inputs.types(), document)
	if err == nil && access.kind == public && shape.HasUser && !shape.UserOptional {
		err = fmt.Errorf("the route is public, so %s can be empty. Use *%s", shape.UserField, r.inputs.user)
	}
	return shape, err
}

// documented removes what only http.ServeMux knows from a path.
var documented = strings.NewReplacer("{$}", "", "...}", "}")

func (r *Router) operationID(route, function, id string) (string, error) {
	if id == "" {
		if !funcname.Stable(function) {
			return "", errors.New("the handler has no name. Set ID in web.Route, or use a method")
		}
		id = operationID(function)
	}
	if other, used := r.operations[id]; used {
		return "", fmt.Errorf("%s has the same operation ID %q. Set ID in web.Route", other, id)
	}
	r.operations[id] = route
	return id, nil
}

// operationID turns services.ProjectService.List into projectList, and main.list into list.
func operationID(function string) string {
	parts := strings.Split(function, ".")
	method := parts[len(parts)-1]
	if len(parts) < 3 {
		return lowerFirst(method)
	}
	component := parts[len(parts)-2]
	for _, layer := range []string{"Service", "Controller"} {
		component = cmp.Or(strings.TrimSuffix(component, layer), component)
	}
	return lowerFirst(component) + strings.ToUpper(method[:1]) + method[1:]
}

// tagOf turns *controllers.ProjectController into project.
func tagOf(component any) string {
	name := reflect.Indirect(reflect.ValueOf(component)).Type().Name()
	return lowerFirst(cmp.Or(strings.TrimSuffix(name, "Controller"), name))
}

func lowerFirst(s string) string { return strings.ToLower(s[:1]) + s[1:] }

// routeHandler does the steps of one request: rate limit, user, permission, input, handler, output.
type routeHandler struct {
	pattern     string
	route       Route
	endpoint    endpoint
	shape       *input.Shape
	statuses    []int
	inputs      *Inputs
	limiter     limiter
	readTimeout time.Duration
}

func (h *routeHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setRoute(r, h.pattern)
	protect(w.Header())
	if err := h.serve(w, r); err != nil {
		fail(w, r, err)
	}
}

type userKey struct{}

// UserOf returns the user of a route from Router.Handle. A route with web.Public has none.
func UserOf[U any](ctx context.Context) (user U, ok bool) {
	user, ok = ctx.Value(userKey{}).(U)
	return user, ok
}

// plainHandler does the steps before an http.Handler: rate limit, user and permission.
type plainHandler struct {
	pattern string
	route   Route
	handler http.Handler
	inputs  *Inputs
	limiter limiter
}

func (h *plainHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setRoute(r, h.pattern)
	if err := h.limiter.admit(r.RemoteAddr); err != nil {
		fail(w, r, err)
		return
	}
	user, err := h.inputs.admit(r, h.route.Access, false)
	if err != nil {
		fail(w, r, err)
		return
	}
	ctx := context.WithValue(r.Context(), userKey{}, user)
	if h.route.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.route.Timeout)
		defer cancel()
	}
	r = r.WithContext(ctx)
	if h.route.MaxBody > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, h.route.MaxBody)
	}
	h.handler.ServeHTTP(w, r)
}

func (h *routeHandler) serve(w http.ResponseWriter, r *http.Request) error {
	if err := h.limiter.admit(r.RemoteAddr); err != nil {
		return err
	}
	if h.route.Timeout > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), h.route.Timeout)
		defer cancel()
		r = r.WithContext(ctx)
	}
	user, err := h.inputs.admit(r, h.route.Access, h.shape.HasUser)
	if err != nil {
		return err
	}
	out, err := h.endpoint.call(r, func(target any) error { return h.shape.Read(w, r, user, h.route.MaxBody, h.readTimeout, target) })
	if err != nil {
		return err
	}
	return send(w, r, h.statuses, out)
}
