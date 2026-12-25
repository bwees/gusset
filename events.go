package gusset

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"reflect"

	"github.com/bwees/gusset/internal/events"
	"github.com/bwees/gusset/internal/funcname"
)

// Events calls the handlers of an event. A component asks for it in its constructor.
type Events struct{ bus *events.Bus }

// Publish calls the AnyEvent handler and then each Event handler of E now, one after the other. The first error stops the others and goes to the caller. In
// a gusset.Tx, the handlers use the same transaction, and an error rolls it back. The EventEverywhere handlers run after the
// commit.
func (e *Events) Publish[E any](ctx context.Context, event E) error { return e.bus.Publish(ctx, event) }

// Broadcaster carries messages to each process of the application, also to the one that sends. The module broadcast.Postgres
// has one. An application can have a component with these methods for a different system.
type Broadcaster interface {
	// Broadcast sends one message. It joins the transaction in ctx, if there is one.
	Broadcast(ctx context.Context, topic string, message []byte) error
	// Listen calls message for each message of the topic, in order, until stop. ready says that each later message arrives.
	// lost says that messages can be missing until the next ready.
	Listen(topic string, message func([]byte), ready, lost func()) (stop func())
}

// Event runs fn inside Publish, in the process and the transaction of the publisher. An error stops the publisher. For slow
// work, or work that can fail, add a job in fn.
func (h *Handlers) Event[E any](fn func(context.Context, E) error) {
	h.bus.Handle(reflect.TypeFor[E](), func(ctx context.Context, event any) error { return fn(ctx, event.(E)) })
}

// AnyEvent runs fn inside each Publish, before the Event handlers of the event. It is for a history or an audit log: fn gets the
// events in the order of the Publish calls, also when a handler publishes an event. An application can have one.
func (h *Handlers) AnyEvent(fn func(ctx context.Context, event any) error) {
	h.bus.HandleAny(funcname.Of(fn), fn)
}

// EventEverywhere runs fn in each process after the commit. It runs one time, and a process that is not connected misses the
// event. Use it only for data in memory, such as a cache.
func (h *Handlers) EventEverywhere[E any](fn func(context.Context, E) error) {
	h.bus.HandleEverywhere(reflect.TypeFor[E](), funcname.Of(fn), decoded(fn))
}

// decoded gives the JSON of a value to a method.
func decoded[T any](fn func(context.Context, T) error) func(context.Context, []byte) error {
	return func(ctx context.Context, payload []byte) error {
		var v T
		if err := json.Unmarshal(payload, &v); err != nil {
			return fmt.Errorf("read %T: %w", v, err)
		}
		return fn(ctx, v)
	}
}
