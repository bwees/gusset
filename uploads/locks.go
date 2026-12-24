package uploads

import (
	"context"
	"sync"

	tusd "github.com/tus/tusd/v2/pkg/handler"
)

// locks permits one request for each upload. They are in memory: a lock in a file stays after a kill, and a container often has
// the same process ID again.
type locks struct {
	mu   sync.Mutex
	held map[string]holder
}

type holder struct {
	stop func() // asks the holder to end
	free chan struct{}
}

// try takes the lock, or returns its holder.
func (l *locks) try(id string, stop func()) (other holder, taken bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if other, busy := l.held[id]; busy {
		return other, false
	}
	l.held[id] = holder{stop, make(chan struct{})}
	return holder{}, true
}

func (l *locks) unlock(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	close(l.held[id].free)
	delete(l.held, id)
}

// lock is for tusd.
type lock struct {
	*locks
	id string
}

func (l *locks) NewLock(id string) (tusd.Lock, error) { return lock{l, id}, nil }

// Lock stops an old request that hangs, and waits for its end.
func (l lock) Lock(ctx context.Context, stop func()) error {
	for {
		other, taken := l.try(l.id, stop)
		if taken {
			return nil
		}
		other.stop()
		select {
		case <-ctx.Done():
			return tusd.ErrLockTimeout
		case <-other.free:
		}
	}
}

func (l lock) Unlock() error { l.unlock(l.id); return nil }
