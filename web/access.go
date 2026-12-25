package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/input"
	"github.com/bwees/gusset/internal/schema"
)

// Permitted is a user type for web.Needs. The application decides what a permission means.
type Permitted interface{ Can(permission string) bool }

// Access says who can use a route. Its zero value is not a rule, and stops the startup.
type Access struct {
	kind       accessKind
	permission string
	err        error
}

type accessKind int

const (
	public accessKind = iota + 1
	signedIn
)

// Public opens a route for everybody.
func Public() Access { return Access{kind: public} }

// SignedIn is for each user that the sign-in of the application finds.
func SignedIn() Access { return Access{kind: signedIn} }

// Needs is for each user whose method Can permits it.
func Needs[P ~string](permission P) Access {
	a := Access{kind: signedIn, permission: string(permission)}
	if permission == "" {
		a.err = errors.New("web.Needs has an empty permission. Use web.SignedIn if each user can use the route")
	} else if known := schema.FixedValues(reflect.TypeFor[P]()); known != nil && !slices.Contains(known, any(a.permission)) {
		a.err = fmt.Errorf("%q is not in %s.Values", a.permission, reflect.TypeFor[P]())
	}
	return a
}

var errPermissionMissing = apperr.New(apperr.KindForbidden, "permission_missing", "")

func (a Access) check(ctx context.Context, user any) error {
	if a.permission == "" || user.(Permitted).Can(a.permission) {
		return nil
	}
	slog.WarnContext(ctx, "permission refused", "permission", a.permission)
	return errPermissionMissing.With("you do not have the permission %q", a.permission)
}

// Inputs has the types that come from the request and not from a tag, such as the current user. A component gets it in
// RegisterInputs.
type Inputs struct {
	document  *schema.Document
	user      reflect.Type
	signIn    input.Resolver
	resolvers map[reflect.Type]input.Resolver
	schemes   map[reflect.Type][]string // the names of the ways to sign in
	errs      []error
}

func newInputs(document *schema.Document) *Inputs {
	in := &Inputs{document: document, resolvers: map[reflect.Type]input.Resolver{}, schemes: map[reflect.Type][]string{}}
	in.Resolve(func(_ context.Context, r *http.Request) (Client, error) { return clientOf(r), nil })
	return in
}

// Scheme is a way to sign in, for the OpenAPI document.
type Scheme struct {
	Name     string
	Security Security
}

// Security has the fields of a security scheme in OpenAPI, such as {Type: "apiKey", In: "header", Name: "X-Api-Key"}.
type Security struct{ Type, Scheme, In, Name string }

// Bearer is a sign-in with the header Authorization.
var Bearer = Scheme{Name: "bearer", Security: Security{Type: "http", Scheme: "bearer"}}

// Cookie is a sign-in with the cookie of that name.
func Cookie(name string) Scheme {
	return Scheme{Name: "cookie", Security: Security{Type: "apiKey", In: "cookie", Name: name}}
}

// SignIn is how the application finds the user of a request. It runs before gusset reads the body. Return
// apperr.Unauthorized when nobody is signed in. A different error, such as from the database, is not a 401.
func (in *Inputs) SignIn[U any](fn func(ctx context.Context, r *http.Request) (U, error), schemes ...Scheme) {
	t := reflect.TypeFor[U]()
	if in.user != nil {
		in.errs = append(in.errs, fmt.Errorf("SignIn is called for %s and for %s. Remove one", in.user, t))
		return
	}
	in.user, in.signIn = t, func(ctx context.Context, r *http.Request) (any, error) { return fn(ctx, r) }
	in.addSchemes(t, schemes)
}

// Resolve fills each input field of type T with the result of fn. When fn returns an error, the handler does not run.
func (in *Inputs) Resolve[T any](fn func(ctx context.Context, r *http.Request) (T, error), schemes ...Scheme) {
	t := reflect.TypeFor[T]()
	if _, exists := in.resolvers[t]; exists {
		in.errs = append(in.errs, fmt.Errorf("RegisterInputs has two functions for %s. Remove one", t))
	}
	in.resolvers[t] = func(ctx context.Context, r *http.Request) (any, error) { return fn(ctx, r) }
	in.addSchemes(t, schemes)
}

func (in *Inputs) addSchemes(t reflect.Type, schemes []Scheme) {
	for _, s := range schemes {
		in.document.AddSecurity(s.Name, schema.Security(s.Security))
		in.schemes[t] = append(in.schemes[t], s.Name)
	}
}

func (in *Inputs) types() input.Types {
	return input.Types{User: in.user, Resolvers: in.resolvers}
}

// resolver returns the function for the user or for a type of Resolve.
func (in *Inputs) resolver(t reflect.Type) (input.Resolver, bool) {
	if t == in.user {
		return in.signIn, true
	}
	resolve, ok := in.resolvers[t]
	return resolve, ok
}

func (in *Inputs) checkAccess(a Access) error {
	switch {
	case a.err != nil:
		return a.err
	case a.kind == 0:
		return errors.New("no access rule. Set Access in web.Route to web.Needs, web.SignedIn or web.Public")
	case a.kind == signedIn && in.user == nil:
		return errors.New("the route needs a user, and no component calls SignIn in RegisterInputs")
	case a.permission != "" && !in.user.Implements(reflect.TypeFor[Permitted]()):
		return fmt.Errorf("web.Needs asks %s, and it has no method Can(permission string) bool", in.user)
	}
	return nil
}

func (in *Inputs) securityOf(a Access, resolved []reflect.Type) []string {
	if a.kind == public {
		return nil
	}
	names := slices.Clone(in.schemes[in.user])
	for _, t := range resolved {
		names = append(names, in.schemes[t]...)
	}
	return names
}

// admit finds the user and checks the rule. A public route gets a user only when its input has a field for one.
func (in *Inputs) admit(r *http.Request, a Access, wanted bool) (any, error) {
	if a.kind == public && (!wanted || in.signIn == nil) {
		return nil, nil
	}
	user, err := in.signIn(r.Context(), r)
	switch {
	case a.kind == public && errors.Is(err, apperr.ErrUnauthorized):
		return nil, nil
	case err != nil || a.kind == public:
		return user, err
	}
	return user, a.check(r.Context(), user)
}
