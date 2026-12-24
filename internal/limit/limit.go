// Package limit permits a number of actions for each key in a time.
package limit

import (
	"maps"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter permits number actions at once. After that, one action becomes free in each part of the time.
type Limiter[K comparable] struct {
	number int
	per    time.Duration
	now    func() time.Time

	mu      sync.Mutex
	keys    map[K]*rate.Limiter
	cleaned time.Time
}

func New[K comparable](number int, per time.Duration, now func() time.Time) *Limiter[K] {
	return &Limiter[K]{number: number, per: per, now: now, keys: map[K]*rate.Limiter{}, cleaned: now()}
}

// Take counts an action. If the limit refuses it, it does not count, and wait is the time until the next one is free.
func (l *Limiter[K]) Take(key K) (wait time.Duration) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.cleaned) >= l.per {
		maps.DeleteFunc(l.keys, func(_ K, r *rate.Limiter) bool { return r.TokensAt(now) >= float64(l.number) })
		l.cleaned = now
	}
	one, known := l.keys[key]
	if !known {
		one = rate.NewLimiter(rate.Every(l.per/time.Duration(l.number)), l.number)
		l.keys[key] = one
	}
	action := one.ReserveN(now, 1)
	if wait = action.DelayFrom(now); wait > 0 {
		action.CancelAt(now)
	}
	return wait
}

// Forget makes all actions of the key free.
func (l *Limiter[K]) Forget(key K) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.keys, key)
}
