package gussettest

import "sync"

// Calls records what a fake got. It is safe for handlers that run at the same time.
type Calls[T any] struct {
	mu     sync.Mutex
	all    []T
	errors []error
}

// Record stores the call. It returns an error and stores nothing if FailNext asks for a failure.
func (c *Calls[T]) Record(call T) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.errors) > 0 {
		err := c.errors[0]
		c.errors = c.errors[1:]
		return err
	}
	c.all = append(c.all, call)
	return nil
}

// All are the calls that did not fail, in order.
func (c *Calls[T]) All() []T {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]T{}, c.all...)
}

// FailNext makes the next calls fail.
func (c *Calls[T]) FailNext(times int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for range times {
		c.errors = append(c.errors, err)
	}
}
