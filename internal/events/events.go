// Package events calls the handlers of an event in the process that publishes it, and in each other process.
package events

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwees/gusset/internal/requestid"
	"github.com/bwees/gusset/internal/safe"
	"github.com/bwees/gusset/internal/tap"
	"github.com/bwees/gusset/internal/tx"
)

const (
	// EverywhereTimeout is the time for one handler of EventEverywhere.
	EverywhereTimeout = 10 * time.Second

	topic     = "events"
	queueSize = 256
)

// Broadcaster carries messages to each process of the application, also to the one that sends.
type Broadcaster interface {
	Broadcast(ctx context.Context, topic string, message []byte) error
	Listen(topic string, message func([]byte), ready, lost func()) (stop func())
}

// Bus has the handlers of one application.
type Bus struct {
	// Tap gets each event after its commit.
	Tap tap.Tap

	handlers   map[reflect.Type][]Handler
	everywhere map[string][]everywhere
	between    Broadcaster // nil means one process
	stop       func()
}

// Handler gets the event with its type.
type Handler func(ctx context.Context, event any) error

type everywhere struct {
	name string
	run  func(ctx context.Context, payload []byte) error
}

func New() *Bus {
	return &Bus{handlers: map[reflect.Type][]Handler{}, everywhere: map[string][]everywhere{}, stop: func() {}}
}

// Use connects the bus to the other processes.
func (b *Bus) Use(between Broadcaster) { b.between = between }

// Between returns nil for one process.
func (b *Bus) Between() Broadcaster { return b.between }

// Handle calls h inside Publish.
func (b *Bus) Handle(event reflect.Type, h Handler) {
	b.handlers[event] = append(b.handlers[event], h)
}

// HandleEverywhere calls run in each process after the commit, with the JSON of the event.
func (b *Bus) HandleEverywhere(event reflect.Type, name string, run func(ctx context.Context, payload []byte) error) {
	b.everywhere[key(event)] = append(b.everywhere[key(event)], everywhere{name, run})
}

// key names a type in a message. Two packages with an equal name are different.
func key(t reflect.Type) string { return t.PkgPath() + "." + t.Name() }

// NeedsAllProcesses reports whether an event must reach each process.
func (b *Bus) NeedsAllProcesses() bool { return len(b.everywhere) > 0 }

type publishing struct{}

// Publish calls the handlers one after the other. The first error stops the others, and fails the transaction in ctx.
func (b *Bus) Publish(ctx context.Context, event any) error {
	t := reflect.TypeOf(event)
	path, _ := ctx.Value(publishing{}).([]reflect.Type)
	if slices.Contains(path, t) {
		return fmt.Errorf("circle of events: %s. Use a job for one of them", circle(append(slices.Clip(path), t)))
	}
	tx.AfterCommit(ctx, func() { b.Tap.Tell(event) })
	inside := context.WithValue(ctx, publishing{}, append(slices.Clip(path), t))
	for _, handle := range b.handlers[t] {
		if err := handle(inside, event); err != nil {
			tx.Abort(ctx, err)
			return err
		}
	}
	if len(b.everywhere[key(t)]) == 0 {
		return nil
	}
	return b.sendEverywhere(ctx, key(t), event)
}

func circle(path []reflect.Type) string {
	names := make([]string, len(path))
	for i, t := range path {
		names[i] = t.String()
	}
	return strings.Join(names, " -> ")
}

// message is one event on its way to all processes.
type message struct {
	Event     string         `json:"event"`
	RequestID string         `json:"requestId,omitzero"`
	Payload   jsontext.Value `json:"payload"`
}

func (b *Bus) sendEverywhere(ctx context.Context, name string, event any) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	m := message{name, requestid.From(ctx), payload}
	if b.between == nil {
		tx.AfterCommit(ctx, func() { b.deliver(m) })
		return nil
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return b.between.Broadcast(ctx, topic, encoded)
}

func (b *Bus) deliver(m message) {
	for _, h := range b.everywhere[m.Event] {
		ctx, cancel := context.WithTimeout(requestid.With(context.Background(), m.RequestID), EverywhereTimeout)
		if err := safe.Call(func() error { return h.run(ctx, m.Payload) }); err != nil {
			slog.ErrorContext(ctx, "handler failed", "handler", h.name, "error", err)
		}
		cancel()
	}
}

// Start listens to the other processes. A slow handler does not stop the live events, because it has its own queue.
func (b *Bus) Start() {
	if b.between == nil || !b.NeedsAllProcesses() {
		return
	}
	queue := make(chan message, queueSize)
	var running sync.WaitGroup
	running.Go(func() {
		for m := range queue {
			b.deliver(m)
		}
	})
	unsubscribe := b.between.Listen(topic, func(encoded []byte) {
		var m message
		if err := json.Unmarshal(encoded, &m); err != nil {
			slog.Error("an event from a different version of the application", "error", err)
			return
		}
		queue <- m
	}, func() {}, func() {})
	b.stop = func() { unsubscribe(); close(queue); running.Wait() }
}

func (b *Bus) Stop() { b.stop(); b.stop = func() {} }
