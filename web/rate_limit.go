package web

import (
	"errors"
	"maps"
	"net/netip"
	"sync"
	"time"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/clock"

	"golang.org/x/time/rate"
)

// ipv6Client is the network that one customer of an internet provider gets.
const ipv6Client = 64

// RateLimit is how many requests a route accepts from one client address. The zero value is no limit.
type RateLimit struct {
	Requests int
	Per      time.Duration
}

func (l RateLimit) check() error {
	if l != (RateLimit{}) && (l.Requests <= 0 || l.Per <= 0) {
		return errors.New("web.RateLimit needs Requests and Per, both above zero")
	}
	return nil
}

type limiter struct {
	limit RateLimit
	clock *clock.Clock

	mu      sync.Mutex
	clients map[netip.Prefix]*rate.Limiter
	cleaned time.Time
}

func newLimiter(limit RateLimit, clock *clock.Clock) *limiter {
	return &limiter{limit: limit, clock: clock, clients: map[netip.Prefix]*rate.Limiter{}, cleaned: clock.Now()}
}

func (l *limiter) admit(address string) error {
	if l.limit == (RateLimit{}) {
		return nil
	}
	now, key := l.clock.Now(), clientNetwork(address)
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.cleaned) >= l.limit.Per {
		maps.DeleteFunc(l.clients, func(_ netip.Prefix, c *rate.Limiter) bool { return c.TokensAt(now) >= float64(l.limit.Requests) })
		l.cleaned = now
	}
	client, known := l.clients[key]
	if !known {
		client = rate.NewLimiter(rate.Every(l.limit.Per/time.Duration(l.limit.Requests)), l.limit.Requests)
		l.clients[key] = client
	}
	request := client.ReserveN(now, 1)
	wait := request.DelayFrom(now)
	if wait == 0 {
		return nil
	}
	request.CancelAt(now)
	return &apperr.Error{Kind: apperr.KindTooManyRequests, Message: "this address sent too many requests", RetryAfter: wait}
}

func clientNetwork(address string) netip.Prefix {
	a, _ := netip.ParseAddr(address)
	bits := a.BitLen()
	if a.Is6() {
		bits = ipv6Client
	}
	network, _ := a.Prefix(bits)
	return network
}
