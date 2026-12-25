package jobs

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/requestid"
	"github.com/bwees/gusset/internal/tx"
)

const (
	scheduleCheck = time.Second
	maxGaveUp     = 1000
)

type inCommand struct{}

// InCommand marks the ctx of a command. A command ends before a job in memory can run.
func InCommand(ctx context.Context) context.Context {
	return context.WithValue(ctx, inCommand{}, true)
}

// Memory is the default engine. Its work is lost when the process stops. Each message has a goroutine, which waits for
// the start, the due time, the earlier messages of its key and a free worker.
type Memory struct {
	clock    *clock.Clock
	on       *Handlers
	ctx      context.Context // of the handlers
	cancel   context.CancelFunc
	started  chan struct{}
	stopping chan struct{}
	running  sync.WaitGroup
	workers  map[string]chan struct{} // by handler, and "" for the shared ones

	mu       sync.Mutex
	messages map[*entry]bool
	lines    map[string][]*entry // by key, in their order
	plans    map[string]plan
	moved    chan struct{} // closes when a stopped clock has a new time
	gaveUp   []stored      // the oldest first
	lastID   int
}

type entry struct {
	Message
	due     time.Time
	running bool
	turn    chan struct{} // closes when no earlier message of the key is there
}

// plan is the next run of a schedule.
type plan struct {
	times string
	next  time.Time
}

type stored struct {
	message Message
	report  GaveUp
}

// NewMemory returns an engine that waits for Open.
func NewMemory(c *clock.Clock) *Memory {
	return &Memory{
		clock: c, started: make(chan struct{}), stopping: make(chan struct{}),
		messages: map[*entry]bool{}, lines: map[string][]*entry{}, plans: map[string]plan{}, moved: make(chan struct{}),
	}
}

func (m *Memory) Open(on *Handlers) error {
	if on.Only != "" {
		return fmt.Errorf("Only is %q, but the jobs are in memory, and no other process gets them. Remove Only, or add river.Module(river.Postgres)", on.Only)
	}
	m.on = on
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.workers = map[string]chan struct{}{"": make(chan struct{}, SharedWorkers)}
	for _, h := range on.All() {
		if h.Options.WritesOnce {
			return fmt.Errorf("%s has WritesOnce, but the jobs are in memory. Add river.Module, or remove WritesOnce", h.Name)
		}
		if h.Options.Workers > 0 {
			m.workers[h.Name] = make(chan struct{}, h.Options.Workers)
		}
	}
	return nil
}

func (m *Memory) Lock(context.Context) (func(), error) { return func() {}, nil }

func (m *Memory) Start(context.Context) error {
	close(m.started)
	untilStop, cancel := context.WithCancel(m.ctx)
	go func() { <-m.stopping; cancel() }()
	m.running.Go(m.runSchedules)
	m.running.Go(func() { m.on.RunTasks(untilStop, true) })
	m.running.Go(func() { m.on.RunTasks(untilStop, false) })
	return nil
}

func (m *Memory) Stop(ctx context.Context) error {
	m.mu.Lock()
	close(m.stopping) // insert starts nothing after this
	m.mu.Unlock()
	defer m.logLost(ctx)
	defer m.cancel()
	done := make(chan struct{})
	go func() { m.running.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-time.After(StopGrace):
	}
	m.cancel()
	select {
	case <-done:
		return nil
	case <-time.After(StopRest):
		return errors.New("a handler or a long task did not return after its ctx ended")
	}
}

// logLost writes the jobs that did not finish before the stop. A schedule is not a loss, because it runs again.
func (m *Memory) logLost(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lost := map[string]int{}
	for e := range m.messages {
		if !slices.ContainsFunc(m.on.Schedules, func(s Schedule) bool { return s.Name == e.Handler.Name }) {
			lost[e.Handler.Name]++
		}
	}
	if len(lost) > 0 {
		slog.WarnContext(ctx, "the stop lost jobs in memory. Add river.Module to keep them", "jobs", lost)
	}
}

func (m *Memory) runSchedules() {
	ticker := time.NewTicker(scheduleCheck)
	defer ticker.Stop()
	for {
		if err := m.StartDue(m.ctx); err != nil {
			slog.Error("schedule failed", "error", err)
		}
		select {
		case <-m.stopping:
			return
		case <-ticker.C:
		}
	}
}

func (m *Memory) StartDue(ctx context.Context) error {
	var errs []error
	for _, s := range m.on.Schedules {
		times, err := s.Times(ctx)
		if err == nil {
			err = m.look(s, times)
		}
		errs = append(errs, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	close(m.moved)
	m.moved = make(chan struct{})
	return errors.Join(errs...)
}

// look plans the next run of a schedule, and starts a run that is due.
func (m *Memory) look(s Schedule, times string) (err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock.Now()
	p, planned := m.plans[s.Name]
	if !planned && s.AtStart {
		p = plan{times: times, next: now}
	}
	switch {
	case times == "":
		p = plan{}
	case times != p.times:
		p.times = times
		p.next, err = Next(times, now)
	case !p.next.After(now):
		p.next, err = Next(times, now)
		if !m.hasMessage(s.Name) {
			m.gaveUp = slices.DeleteFunc(m.gaveUp, func(g stored) bool { return g.report.Handler == s.Name })
			m.insert(Message{Handler: s.Handler})
		}
	}
	m.plans[s.Name] = p
	return err
}

func (m *Memory) hasMessage(handler string) bool {
	for e := range m.messages {
		if e.Handler.Name == handler {
			return true
		}
	}
	return false
}

func (m *Memory) Insert(ctx context.Context, messages []Message) error {
	if len(messages) == 0 {
		return nil
	}
	if ctx.Value(inCommand{}) != nil {
		return fmt.Errorf("a command has its own process, and jobs in memory do not leave it. Add river.Module to send work to %s", messages[0].Handler.Name)
	}
	tx.AfterCommit(ctx, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, message := range messages {
			m.insert(message)
		}
	})
	return nil
}

func (m *Memory) insert(message Message) {
	line := m.lines[message.Key]
	if message.Unique && slices.ContainsFunc(line, func(e *entry) bool { return !e.running }) {
		return
	}
	e := &entry{Message: message, due: m.clock.Now().Add(message.Delay), turn: make(chan struct{})}
	if len(line) == 0 {
		close(e.turn)
	}
	if message.Key != "" {
		m.lines[message.Key] = append(line, e)
	}
	m.messages[e] = true
	if m.isStopping() {
		return
	}
	m.running.Go(func() {
		if wait(m, m.started) && m.waitUntil(e.due) && wait(m, e.turn) && m.attempts(e) {
			m.remove(e)
		}
	})
}

// wait returns false when the process stops first.
func wait[T any](m *Memory, c <-chan T) bool {
	select {
	case <-m.stopping:
		return false
	case <-c:
		return true
	}
}

func (m *Memory) waitUntil(due time.Time) bool {
	if !m.clock.IsStopped() {
		return wait(m, time.After(time.Until(due)))
	}
	for {
		m.mu.Lock()
		moved, early := m.moved, due.After(m.clock.Now())
		m.mu.Unlock()
		if !early {
			return true
		}
		if !wait(m, moved) {
			return false
		}
	}
}

func (m *Memory) remove(e *entry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.messages, e)
	if e.Key == "" {
		return
	}
	line := m.lines[e.Key]
	wasFirst := line[0] == e
	line = slices.DeleteFunc(line, func(other *entry) bool { return other == e })
	m.lines[e.Key] = line
	if len(line) == 0 {
		delete(m.lines, e.Key)
	} else if wasFirst {
		close(line[0].turn)
	}
}

// attempts returns false when the process stops before the end of the work.
func (m *Memory) attempts(e *entry) bool {
	h := e.Handler
	workers, own := m.workers[h.Name]
	if !own {
		workers = m.workers[""]
	}
	for n := 1; ; n++ {
		select {
		case <-m.stopping:
			return false
		case workers <- struct{}{}:
		}
		result, err := m.attempt(e, n)
		<-workers
		switch result {
		case Done:
			return true
		case Interrupt:
			return false
		case GivenUp:
			m.giveUp(e.Message, n, err)
			return true
		}
		delay := RetryDelay(n)
		if m.clock.IsStopped() {
			delay = 0
		}
		if !wait(m, time.After(delay)) {
			return false
		}
	}
}

func (m *Memory) attempt(e *entry, n int) (Result, error) {
	m.setRunning(e, true)
	defer m.setRunning(e, false)
	ctx, cancel := context.WithTimeout(m.ctx, e.Handler.Options.Timeout)
	defer cancel()
	a := Attempt{Handler: e.Handler, Number: n, Last: n >= e.Handler.Options.Attempts, RequestID: e.RequestID, Stopping: m.isStopping}
	return a.Do(ctx, m.on, func(ctx context.Context) error { return e.Handler.Run(ctx, e.Payload) })
}

func (m *Memory) isStopping() bool {
	select {
	case <-m.stopping:
		return true
	default:
		return false
	}
}

func (m *Memory) setRunning(e *entry, running bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.running = running
}

func (m *Memory) giveUp(message Message, attempts int, err error) {
	g := GaveUp{Handler: message.Handler.Name, Payload: orEmpty(message.Payload), Error: err.Error(), Attempts: attempts, At: m.clock.Now()}
	m.mu.Lock()
	m.lastID++
	g.ID = strconv.Itoa(m.lastID)
	m.gaveUp = append(m.gaveUp, stored{message, g})
	m.gaveUp = m.gaveUp[max(0, len(m.gaveUp)-maxGaveUp):]
	m.mu.Unlock()
	m.on.Report(requestid.With(context.WithoutCancel(m.ctx), message.RequestID), g)
}

func orEmpty(payload []byte) jsontext.Value {
	if len(payload) == 0 {
		return jsontext.Value("{}")
	}
	return payload
}

func (m *Memory) GaveUp(context.Context) ([]GaveUp, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []GaveUp{}
	for _, s := range slices.Backward(m.gaveUp) {
		out = append(out, s.report)
	}
	return out, nil
}

func (m *Memory) Retry(_ context.Context, ids []string) error {
	return m.take(ids, func(s stored) { m.insert(s.message) })
}

func (m *Memory) Forget(_ context.Context, ids []string) error {
	return m.take(ids, func(stored) {})
}

func (m *Memory) take(ids []string, use func(stored)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	taken := make([]stored, len(ids))
	for i, id := range ids {
		at := slices.IndexFunc(m.gaveUp, func(s stored) bool { return s.report.ID == id })
		if at < 0 {
			return apperr.NotFound("work %q that gave up not found", id)
		}
		taken[i] = m.gaveUp[at]
	}
	m.gaveUp = slices.DeleteFunc(m.gaveUp, func(s stored) bool { return slices.Contains(ids, s.report.ID) })
	for _, s := range taken {
		use(s)
	}
	return nil
}

func (m *Memory) Waiting(context.Context) ([]Waiting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	byHandler := map[string]Waiting{}
	now := m.clock.Now()
	for e := range m.messages {
		if e.running || e.due.After(now) {
			continue
		}
		w := byHandler[e.Handler.Name]
		byHandler[e.Handler.Name] = Waiting{e.Handler.Name, w.Number + 1, max(w.Oldest, now.Sub(e.due))}
	}
	var out []Waiting
	for _, w := range byHandler {
		out = append(out, w)
	}
	slices.SortFunc(out, func(a, b Waiting) int { return cmp.Compare(a.Handler, b.Handler) })
	return out, nil
}

func (m *Memory) Unfinished(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var names []string
	for e := range m.messages {
		if !e.due.After(m.clock.Now()) {
			names = append(names, e.Handler.Name)
		}
	}
	slices.Sort(names)
	return names, nil
}

var _ Engine = (*Memory)(nil)
