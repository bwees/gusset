package web

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/input"
	"github.com/bwees/gusset/internal/requestid"

	"github.com/jub0bs/cors"
)

// Middleware wraps each request. A component gets it in RegisterMiddleware.
type Middleware struct {
	all []func(http.Handler) http.Handler
}

// Use adds fn. The first function is the outer one.
func (m *Middleware) Use(fn func(http.Handler) http.Handler) { m.all = append(m.all, fn) }

func (m *Middleware) wrap(h http.Handler) http.Handler {
	for _, fn := range slices.Backward(m.all) {
		h = fn(h)
	}
	return h
}

const (
	requestIDHeader  = "X-Request-Id"
	retryAfterHeader = "Retry-After"
	schemeHTTPS      = "https"
	schemeHTTP       = "http"

	preflightAge = 10 * time.Minute

	apiPolicy = "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; sandbox"
)

// Client is who sent the request, for example for the list of sessions.
type Client struct {
	Address   string
	UserAgent string
	// Secure is true for HTTPS, also when a trusted proxy ends the HTTPS connection.
	Secure bool
}

func clientOf(r *http.Request) Client {
	return Client{Address: r.RemoteAddr, UserAgent: r.UserAgent(), Secure: r.URL.Scheme == schemeHTTPS}
}

var safeRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// secure adds the request ID, the address of the client and the headers, and turns a panic into an error.
func (s *server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r, trusted := s.behindProxy(r)
		id := r.Header.Get(requestIDHeader)
		if !trusted || !safeRequestID.MatchString(id) {
			id = uuid.NewV7().String()
		}
		r = r.WithContext(requestid.With(r.Context(), id))
		h := w.Header()
		h.Set(requestIDHeader, id)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if strings.HasPrefix(r.URL.Path, apiPrefix+"/") {
			h.Set("Content-Security-Policy", apiPolicy)
			h.Set("Cache-Control", "no-store")
		}
		defer func() {
			if v := recover(); v == any(http.ErrAbortHandler) {
				panic(v)
			} else if v != nil {
				fail(w, r, fmt.Errorf("panic: %v\n%s", v, debug.Stack()))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// behindProxy puts the address of the client into RemoteAddr and the scheme into URL.Scheme.
// It uses the X-Forwarded headers only when the connection comes from a trusted proxy.
func (s *server) behindProxy(r *http.Request) (*http.Request, bool) {
	scheme := schemeHTTP
	if r.TLS != nil {
		scheme = schemeHTTPS
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, _ := netip.ParseAddr(host)
	peer = peer.Unmap()
	trusted := s.trusts(peer)
	if trusted {
		if proto := last(r.Header.Values("X-Forwarded-Proto")); proto == schemeHTTPS || proto == schemeHTTP {
			scheme = proto
		}
		hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		for i := len(hops) - 1; i >= 0 && s.trusts(peer); i-- {
			hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
			if err != nil {
				break
			}
			peer = hop.Unmap()
		}
	}
	out := r.WithContext(r.Context())
	url := *r.URL
	url.Scheme = scheme
	out.URL = &url
	if peer.IsValid() {
		out.RemoteAddr = peer.String()
	}
	return out, trusted
}

func (s *server) trusts(a netip.Addr) bool {
	if a.IsLoopback() {
		return true
	}
	for _, p := range s.config.TrustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func last(values []string) string {
	if len(values) == 0 {
		return ""
	}
	parts := strings.Split(values[len(values)-1], ",")
	return strings.TrimSpace(parts[len(parts)-1])
}

var errCrossOrigin = apperr.New(apperr.KindForbidden, "cross_origin", "a page of a different site sent this request")

// otherOrigins refuses each change from a page of a different site, except the sites in Origins. Those also get CORS.
func (s *server) otherOrigins(next http.Handler) (http.Handler, error) {
	protect := http.NewCrossOriginProtection()
	for _, origin := range s.config.Origins {
		if err := protect.AddTrustedOrigin(origin); err != nil || strings.Contains(origin, "*") {
			return nil, fmt.Errorf("the origin %q must be a scheme and a host, such as https://app.example.com", origin)
		}
	}
	protect.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fail(w, r, errCrossOrigin) }))
	protected := protect.Handler(next)
	if len(s.config.Origins) == 0 {
		return protected, nil
	}
	share, err := cors.NewMiddleware(cors.Config{
		Origins:                            s.config.Origins,
		Credentialed:                       true,
		DangerouslyTolerateInsecureOrigins: true, // a home network can have no HTTPS
		Methods:                            []string{http.MethodPut, http.MethodPatch, http.MethodDelete},
		RequestHeaders:                     []string{"*"},
		ResponseHeaders:                    []string{requestIDHeader, retryAfterHeader, "Content-Disposition"},
		MaxAgeInSeconds:                    int(preflightAge.Seconds()),
	})
	if err != nil {
		return nil, err
	}
	return share.Wrap(protected), nil
}

// serve selects live events, a route, the web application, or an error.
func (s *server) serve(w http.ResponseWriter, r *http.Request) {
	switch handler, pattern := s.router.mux.Handler(r); {
	case r.URL.Path == livePath && s.live.isUsed():
		setRoute(r, livePath)
		s.live.sockets.ServeHTTP(w, r)
	case r.URL.Path == documentPath && r.Method == http.MethodGet:
		s.sendDocument(w, r)
	case pattern != "":
		s.router.mux.ServeHTTP(w, r)
	case s.router.webApp != nil && !strings.HasPrefix(r.URL.Path, apiPrefix+"/"):
		s.router.webApp.ServeHTTP(w, r)
	default:
		answer := &capture{header: http.Header{}}
		handler.ServeHTTP(answer, r)
		if answer.status == http.StatusMethodNotAllowed {
			w.Header().Set("Allow", answer.header.Get("Allow"))
			fail(w, r, errMethod.with("this route has only %s", answer.header.Get("Allow")))
			return
		}
		fail(w, r, errNoRoute.with("there is no route %s", r.URL.Path))
	}
}

func (s *server) sendDocument(w http.ResponseWriter, r *http.Request) {
	setRoute(r, documentPath)
	document, err := s.document.JSON()
	if err != nil {
		fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", input.JSON)
	_, _ = w.Write(document)
}

// capture reads the answer of the mux for a request that no route takes.
type capture struct {
	header http.Header
	status int
}

func (c *capture) Header() http.Header         { return c.header }
func (c *capture) Write(p []byte) (int, error) { return len(p), nil }
func (c *capture) WriteHeader(status int)      { c.status = status }
