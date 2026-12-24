package secret

import (
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/limit"
)

// Attempts limits wrong attempts for each key, such as an e-mail address. It counts in the memory of the process.
type Attempts[K comparable] struct{ keys *limit.Limiter[K] }

// NewAttempts permits this number of attempts for each key at once. After that, one attempt becomes free in each part of the
// time: with 10 attempts per hour, each 6 minutes.
func NewAttempts[K comparable](clock *gusset.Clock, attempts int, per time.Duration) *Attempts[K] {
	if attempts <= 0 || per <= 0 {
		panic("secret.NewAttempts needs a number of attempts and a time, both above zero")
	}
	return &Attempts[K]{limit.New[K](attempts, per, clock.Now)}
}

// Take counts an attempt. Call it before the check, so that many attempts at the same moment also count. If there are too many,
// it returns an error with the status 429 and the header Retry-After.
func (a *Attempts[K]) Take(key K) error {
	if wait := a.keys.Take(key); wait > 0 {
		return &apperr.Error{Kind: apperr.KindTooManyRequests, Message: "too many attempts", RetryAfter: wait}
	}
	return nil
}

// Forget removes the count. Call it after a correct attempt.
func (a *Attempts[K]) Forget(key K) { a.keys.Forget(key) }
