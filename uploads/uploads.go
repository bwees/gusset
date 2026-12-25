// Package uploads receives large files in parts, with the protocol tus. An upload continues after a lost connection and after a
// restart of the server.
package uploads

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/events"
	"github.com/bwees/gusset/internal/uploads"

	tusd "github.com/tus/tusd/v2/pkg/handler"
	"golang.org/x/exp/slog"
)

const (
	defaultDir  = "data/uploads"
	defaultKeep = 24 * time.Hour

	cleanInterval = 10 * time.Minute
	lockPatience  = 20 * time.Second // the client then asks again

	protocolVersion = "1.0.0"
	methodOverride  = "X-HTTP-Method-Override" // for an old proxy that refuses PATCH
	internalError   = "ERR_INTERNAL_SERVER_ERROR"
)

// Config is a part of the configuration of the application, with the tag envPrefix:"UPLOAD_".
type Config struct {
	// Dir has the parts. Put it on the disk of the final files, so that os.Rename can move a file.
	Dir string `env:"DIR" envDefault:"data/uploads"`
	// Keep is the time without a byte after which gusset removes an upload.
	Keep time.Duration `env:"KEEP" envDefault:"24h" minimum:"1m"`
}

// Module lets a route receive files in parts, with Router.Uploads of the package web.
func Module(c Config) gusset.Module {
	return gusset.Module{Name: "uploads", Layers: gusset.Layers{app.PartLayer: {func(clock *gusset.Clock, bus *events.Bus) (*engine, error) {
		return newEngine(directory{path: cmp.Or(c.Dir, defaultDir), keep: cmp.Or(c.Keep, defaultKeep), clock: clock}, bus)
	}}}}
}

// engine connects the library tusd with the routes. tusd receives the bytes. The engine knows when an upload is complete, and
// calls the application.
type engine struct {
	routes map[string]uploads.Route
	files  directory
	bus    *events.Bus
	locks  *locks
	tus    *tusd.UnroutedHandler
}

func newEngine(files directory, bus *events.Bus) (*engine, error) {
	e := &engine{routes: map[string]uploads.Route{}, files: files, bus: bus, locks: &locks{held: map[string]holder{}}}
	composer := tusd.NewStoreComposer()
	composer.UseCore(files)
	composer.UseLocker(e.locks)
	var err error
	e.tus, err = tusd.NewUnroutedHandler(tusd.Config{
		StoreComposer: composer, AcquireLockTimeout: lockPatience,
		Cors:   &tusd.CorsConfig{Disable: true},                // web.Config.Origins does this
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), // its lines have the ID of the upload, which is a secret
		PreFinishResponseCallback: func(h tusd.HookEvent) (tusd.HTTPResponse, error) {
			u, err := e.files.find(h.Upload.ID)
			if err == nil {
				err = e.save(h.Context, u)
			}
			h.Context.Value(answerKey{}).(*answer).refused = err
			return tusd.HTTPResponse{}, err
		},
	})
	return e, err
}

func (e *engine) Bind(pattern string, route uploads.Route) { e.routes[pattern] = route }

func (e *engine) OnStart(context.Context) error { return e.files.create() }

// clean is an event, because each process has its own directory.
type clean struct{}

func (e *engine) RegisterHandlers(h *gusset.Handlers) {
	h.Every(cleanInterval, e.startClean, gusset.HandlerOptions{Name: "uploads.clean"})
	h.EventEverywhere(e.clean)
}

func (e *engine) startClean(ctx context.Context) error { return e.bus.PublishEverywhere(ctx, clean{}) }

func (e *engine) clean(ctx context.Context, _ clean) error {
	ids, err := e.files.all()
	for _, id := range ids {
		if _, unused := e.locks.try(id, func() {}); unused {
			if e.files.isOld(id) {
				err = errors.Join(err, withoutID(id, e.remove(ctx, id)))
			}
			e.locks.unlock(id)
		}
	}
	return err
}

// withoutID removes the ID from the text of an error, such as one of os.Rename. The ID is a secret, and the error goes to the log.
func withoutID(id string, err error) error {
	if err == nil {
		return nil
	}
	return hidden{err, id}
}

type hidden struct {
	error
	id string
}

func (h hidden) Error() string { return strings.ReplaceAll(h.error.Error(), h.id, "{upload}") }
func (h hidden) Unwrap() error { return h.error }

func (e *engine) Create(ctx context.Context, pattern string, size int64, item []byte) (string, error) {
	u := &upload{Route: pattern, Item: item, Size: size, id: rand.Text()}
	e.locks.try(u.id, func() {}) // nobody else knows the ID
	defer e.locks.unlock(u.id)
	if err := e.files.add(u.id, u.info); err != nil {
		return "", withoutID(u.id, errors.Join(err, e.files.remove(u.id), e.cancel(ctx, u)))
	}
	if size > 0 {
		return u.id, nil
	}
	err := e.save(ctx, u)
	if err != nil && !refused(err) { // the client does not know the ID, so it cannot ask again
		err = errors.Join(err, e.remove(ctx, u.id))
	}
	return u.id, withoutID(u.id, err)
}

// save gives the complete file to the application. It continues when the client goes away, because the client asks again and
// waits for the result.
func (e *engine) save(ctx context.Context, u *upload) error {
	err := e.routes[u.Route].Save(context.WithoutCancel(ctx), u.Item, e.files.data(u.id))
	if refused(err) {
		return errors.Join(err, e.files.remove(u.id))
	} else if err != nil {
		return err
	}
	return e.files.finish(u.id)
}

// refused reports whether a new attempt cannot help.
func refused(err error) bool {
	expected, ok := errors.AsType[*apperr.Error](err)
	return ok && expected.Kind != apperr.KindUnavailable
}

func (e *engine) cancel(ctx context.Context, u *upload) error {
	route, ok := e.routes[u.Route]
	if !ok { // an older version of the application had it
		return nil
	}
	return route.Cancel(context.WithoutCancel(ctx), u.Item)
}

// remove deletes an upload, and calls the application if it did not get the file.
func (e *engine) remove(ctx context.Context, id string) error {
	u, err := e.files.find(id)
	if err == nil && !u.finished {
		err = e.cancel(ctx, u)
	}
	if err != nil && !errors.Is(err, errUnknown) {
		return err
	}
	return e.files.remove(id)
}

func (e *engine) locked(ctx context.Context, id string, fn func() error) error {
	ctx, cancel := context.WithTimeout(ctx, lockPatience)
	defer cancel()
	if err := (lock{e.locks, id}).Lock(ctx, func() {}); err != nil {
		return apperr.Unavailable("a different request for this upload did not end")
	}
	defer e.locks.unlock(id)
	return fn()
}

var validID = regexp.MustCompile(`^[A-Z2-7]{26}$`)

func (e *engine) Serve(w http.ResponseWriter, r *http.Request, pattern, id string) error {
	if !validID.MatchString(id) {
		return errUnknown
	}
	return withoutID(id, e.serve(w, r, pattern, id))
}

func (e *engine) serve(w http.ResponseWriter, r *http.Request, pattern, id string) error {
	r = r.Clone(r.Context())
	if method := r.Header.Get(methodOverride); r.Method == http.MethodPost && method != "" {
		r.Method = method
	}
	var found *upload
	err := e.locked(r.Context(), id, func() (err error) {
		found, err = e.files.find(id)
		switch {
		case err != nil:
			return err
		case found.lost || found.Route != pattern:
			return errUnknown
		case r.Method == http.MethodDelete:
			return e.remove(r.Context(), id)
		case found.isComplete() && !found.finished: // the application had an error, or the process stopped
			return e.save(r.Context(), found)
		}
		return nil
	})
	w.Header().Set("Tus-Resumable", protocolVersion)
	switch {
	case err != nil:
		return err
	case r.Method == http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPatch && !found.isComplete():
		return e.receive(w, r, id)
	case r.Method == http.MethodPatch: // a client that lost the last answer sends the last part again
		found.describe(w)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodHead:
		found.describe(w)
	default:
		return apperr.Invalid("the header %s must be PATCH or DELETE", methodOverride)
	}
	return nil
}

func (u *upload) describe(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Upload-Offset", strconv.FormatInt(u.offset, 10))
	w.Header().Set("Upload-Length", strconv.FormatInt(u.Size, 10))
}

type answerKey struct{}

// answer keeps an error of tusd, so that it gets the form of each other error.
type answer struct {
	http.ResponseWriter
	refused error // by the application
	status  int
	text    []byte
}

func (a *answer) WriteHeader(status int) {
	if a.status = status; status < http.StatusBadRequest {
		a.ResponseWriter.WriteHeader(status)
	}
}

func (a *answer) Write(text []byte) (int, error) {
	a.text = append(a.text, text...)
	return len(text), nil
}
func (a *answer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func (a *answer) error() error {
	code, text, _ := strings.Cut(strings.TrimSpace(string(a.text)), ": ")
	switch {
	case a.refused != nil:
		return a.refused
	case a.status < http.StatusBadRequest:
		return nil
	case code == internalError:
		return errors.New(text)
	case a.status == http.StatusConflict:
		return apperr.Conflict("%s", text)
	case a.status == http.StatusRequestEntityTooLarge:
		return apperr.TooLarge("%s", text)
	case a.status == http.StatusNotFound:
		return errUnknown
	case a.status >= http.StatusInternalServerError:
		return apperr.Unavailable("%s", text)
	}
	return apperr.Invalid("%s", text)
}

// receive lets tusd write the part. A new request for the same upload stops an old one that hangs.
func (e *engine) receive(w http.ResponseWriter, r *http.Request, id string) error {
	a := &answer{ResponseWriter: w}
	r = r.WithContext(context.WithValue(r.Context(), answerKey{}, a))
	r.URL.Path = id
	e.tus.Middleware(http.HandlerFunc(e.tus.PatchFile)).ServeHTTP(a, r)
	connection := http.NewResponseController(w) // tusd sets limits for the connection, and the next request can use it too
	_ = connection.SetReadDeadline(time.Time{})
	_ = connection.SetWriteDeadline(time.Time{})
	err := a.error()
	if err != nil {
		w.Header().Del("Content-Length")
	}
	return err
}
