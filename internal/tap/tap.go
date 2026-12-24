// Package tap shows a test what an application sent.
package tap

import "sync"

// Tap calls each function that a test added, for each value.
type Tap struct {
	mu  sync.RWMutex
	all []func(any)
}

// Add adds a function. It must not block.
func (t *Tap) Add(fn func(any)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.all = append(t.all, fn)
}

func (t *Tap) Tell(v any) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, fn := range t.all {
		fn(v)
	}
}
