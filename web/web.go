// Package web serves the methods of an application over HTTP, sends live events to browsers, and writes the OpenAPI document.
package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/events"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/metrics"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/internal/rooms"
	"github.com/bwees/gusset/internal/schema"
	"github.com/bwees/gusset/internal/uploads"
)

const (
	apiPrefix    = "/api"
	documentPath = apiPrefix + "/openapi.json"
	livezPath    = "/livez"
	readyzPath   = "/readyz"

	headerTimeout = 10 * time.Second
	idleTimeout   = 2 * time.Minute
	readTimeout   = 30 * time.Second
	writeTimeout  = 30 * time.Second
	stopTimeout   = 20 * time.Second
	healthTimeout = 5 * time.Second
)

// Config is a part of the configuration of the application, with the tag envPrefix:"WEB_".
type Config struct {
	// Address is where the server listens. Without it, the server uses the variable PORT, and then Port.
	Address string `env:"ADDRESS"`
	// Port is the default of the variable PORT. Set it in your code. Without it, the default is 8080.
	Port uint16 `env:"-"`
	// ReadTimeout is the time to read a JSON body, and how long another body can stop. An upload has its own limit. The default
	// is 30 s.
	ReadTimeout time.Duration `env:"READ_TIMEOUT"`
	// WriteTimeout is the time in which a client must read each 64 KB of its response. The default is 30 s. A long download has
	// no other limit.
	WriteTimeout time.Duration `env:"WRITE_TIMEOUT"`
	// Origins are other sites whose pages can use this API with the cookies of the user, such as https://app.example.com.
	// "*" is all sites. Their pages cannot use fetch with a cookie.
	Origins []string `env:"ORIGINS"`
	// TrustedProxies can set the X-Forwarded headers and X-Request-Id. The own machine always can.
	TrustedProxies []netip.Prefix `env:"TRUSTED_PROXIES"`
	// Live changes the limits of live events.
	Live LiveConfig `env:"-"`
}

// Module is the web server.
func Module(c Config) gusset.Module {
	return gusset.Module{Name: "web", Layers: gusset.Layers{app.PartLayer: {
		func(clk *clock.Clock, info process.Info, bus *events.Bus, counts *rooms.Rooms, m *metrics.Metrics) *server {
			return newServer(c, clk, info, bus, counts, m)
		},
	}}}
}

// server is the part of the application for HTTP.
type server struct {
	config   Config
	info     process.Info
	metrics  *metrics.Metrics
	document *schema.Document

	inputs     *Inputs
	middleware *Middleware
	router     *Router
	live       *endpoints

	handler     http.Handler // after Check
	warnOfProxy sync.Once
	http        *http.Server
	ready       atomic.Bool
	address     string // after Start
}

func newServer(c Config, clk *clock.Clock, info process.Info, bus *events.Bus, counts *rooms.Rooms, m *metrics.Metrics) *server {
	c.Address = cmp.Or(info.WebAddress, c.Address, fmt.Sprintf(":%d", cmp.Or(info.Port, process.PortOr(c.Port))))
	c.ReadTimeout, c.WriteTimeout = cmp.Or(c.ReadTimeout, readTimeout), cmp.Or(c.WriteTimeout, writeTimeout)
	document := schema.NewDocument(info.Name, process.Version())
	inputs := newInputs(document)
	live := &endpoints{bus: bus, counts: counts, events: map[string]reflect.Type{}}
	s := &server{
		config: c, info: info, metrics: m, document: document,
		inputs: inputs, middleware: &Middleware{}, live: live,
		router: &Router{document: document, inputs: inputs, live: live, clock: clk, readTimeout: c.ReadTimeout, mux: http.NewServeMux(), operations: map[string]string{}, uploads: map[string]uploads.Route{}},
	}
	m.WatchLive(func() int { return counts.Connections(string(Everyone)) })
	return s
}

// ConfiguredPort is for the command config.
func (s *server) ConfiguredPort() uint16 { return s.config.Port }

// Methods has RegisterInputs first, because a route needs the type of the user.
func (s *server) Methods() []app.Method {
	return []app.Method{
		app.Calls(func(c interface{ RegisterInputs(in *Inputs) }) { c.RegisterInputs(s.inputs) }),
		app.Calls(func(c interface{ RegisterMiddleware(m *Middleware) }) { c.RegisterMiddleware(s.middleware) }),
		app.Calls(func(c interface{ RegisterRoutes(r *Router) }) {
			s.router.tag = tagOf(c)
			c.RegisterRoutes(s.router)
		}),
		app.Finds(func(b gusset.Broadcaster) { s.live.between = b }),
		app.Finds(func(e uploads.Engine) { s.router.engine = e }),
	}
}

func (s *server) Check() error {
	if s.config.ReadTimeout < 0 || s.config.WriteTimeout < 0 {
		return errors.New("WEB_READ_TIMEOUT and WEB_WRITE_TIMEOUT must be more than 0")
	}
	protected, err := s.otherOrigins(s.middleware.wrap(http.HandlerFunc(s.serve)))
	if err := errors.Join(append(append(s.inputs.errs, s.router.errs...), err, s.router.bindUploads(), s.live.check(s.config.Live, s.info.Only))...); err != nil {
		return err
	}
	s.document.AddLive(s.live.events)
	s.handler = s.observe(s.secure(protected))
	s.http = &http.Server{Handler: s, ReadHeaderTimeout: headerTimeout, IdleTimeout: idleTimeout, ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn)}
	return nil
}

// ServeHTTP answers the health checks before all other code, so that a middleware cannot change them.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == livezPath:
		health(w, true)
	case r.URL.Path == readyzPath:
		health(w, s.ready.Load())
	case s.info.Only == jobs.Background:
		http.NotFound(w, r)
	default:
		s.handler.ServeHTTP(w, r)
	}
}

func health(w http.ResponseWriter, ok bool) {
	text := "ok"
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
		text = "not ready"
	}
	_, _ = io.WriteString(w, text+"\n")
}

func (s *server) Start(ctx context.Context) error {
	if files := s.router.files; files != nil {
		var err error
		if s.router.webApp, err = newWebApp(files); err != nil {
			return err
		}
	}
	s.live.start()
	tcp, err := new(net.ListenConfig).Listen(ctx, "tcp", s.config.Address)
	if err != nil {
		return errors.Join(err, s.live.stop(ctx))
	}
	go func() {
		if err := s.http.Serve(&listener{tcp.(*net.TCPListener), s.config.ReadTimeout, s.config.WriteTimeout}); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("the web server stopped", "error", err)
		}
	}()
	s.address = tcp.Addr().String()
	s.ready.Store(true)
	slog.InfoContext(ctx, "web server", "address", s.address)
	return nil
}

// URL is where the test kit finds the running server.
func (s *server) URL() string { return "http://" + s.address }

// LiveEvents has the names that the endpoint of this request sends. The test kit finds a wrong name with it.
func (s *server) LiveEvents(r *http.Request) []string {
	found, _ := s.router.mux.Handler(r)
	if plain, ok := found.(*plainHandler); ok {
		if l, ok := plain.handler.(*Live); ok {
			return l.names
		}
	}
	return nil
}

func (s *server) Stop(ctx context.Context) error {
	s.ready.Store(false)
	time.Sleep(s.info.StopDelay)
	ctx, cancel := context.WithTimeout(ctx, stopTimeout)
	defer cancel()
	err := errors.Join(s.live.stop(ctx), s.http.Shutdown(ctx))
	if err != nil {
		_ = s.http.Close()
		return fmt.Errorf("a request did not end in %s: %w", stopTimeout, err)
	}
	return nil
}

// RegisterCommands adds the commands for a person who operates the application.
func (s *server) RegisterCommands(c *gusset.Commands) {
	c.Add("health", "Ask the running application if it is ready", s.askHealth)
	c.Add("openapi", "Write the OpenAPI document", s.openAPI)
}

func (s *server) openAPI(context.Context, gusset.None) (string, error) {
	document, err := s.document.JSON()
	return string(document), err
}

func (s *server) askHealth(ctx context.Context, _ gusset.None) (gusset.None, error) {
	host, port, err := net.SplitHostPort(s.config.Address)
	if err != nil {
		return gusset.None{}, err
	}
	if ip, err := netip.ParseAddr(host); host == "" || err == nil && ip.IsUnspecified() {
		host = "localhost"
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+readyzPath, nil)
	if err != nil {
		return gusset.None{}, err
	}
	answer, err := http.DefaultClient.Do(r)
	if err != nil {
		return gusset.None{}, err
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		return gusset.None{}, errors.New("the application is not ready")
	}
	return gusset.None{}, nil
}
