package web

import (
	"errors"
	"net/netip"
	"time"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/limit"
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

// limiter has no clients for a route without a limit.
type limiter struct{ clients *limit.Limiter[netip.Prefix] }

func newLimiter(l RateLimit, clock *clock.Clock) limiter {
	if l == (RateLimit{}) {
		return limiter{}
	}
	return limiter{limit.New[netip.Prefix](l.Requests, l.Per, clock.Now)}
}

func (l limiter) admit(address string) error {
	if l.clients == nil {
		return nil
	}
	if wait := l.clients.Take(clientNetwork(address)); wait > 0 {
		return &apperr.Error{Kind: apperr.KindTooManyRequests, Message: "this address sent too many requests", RetryAfter: wait}
	}
	return nil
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
