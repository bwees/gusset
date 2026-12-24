package river

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/tx"

	queue "github.com/riverqueue/river"
)

func (e *engine) Insert(ctx context.Context, messages []jobs.Message) error {
	if len(messages) == 0 {
		return nil
	}
	return tx.Run(ctx, e.db, func(ctx context.Context) error { return e.insert(ctx, messages) })
}

func (e *engine) insert(ctx context.Context, messages []jobs.Message) error {
	keys := map[string]bool{}
	for _, m := range messages {
		if m.Key != "" {
			keys[m.Key] = true
		}
	}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if err := e.lockKey(ctx, key); err != nil {
			return err
		}
	}
	params := make([]queue.InsertManyParams, 0, len(messages))
	lines := map[string]line{}
	for _, m := range messages {
		opts := &queue.InsertOpts{MaxAttempts: m.Handler.Options.Attempts, Queue: queueOf(m.Handler)}
		if m.Delay > 0 {
			opts.ScheduledAt = e.clock.Now().Add(m.Delay)
		}
		if m.Key != "" {
			l, ok := lines[m.Key]
			if !ok {
				var err error
				if l, err = e.line(ctx, m.Key); err != nil {
					return err
				}
			}
			if m.Unique && l.waiting {
				continue
			}
			opts.Pending = l.running || l.waiting
			lines[m.Key] = line{running: l.running, waiting: true}
		}
		if extra := (metadata{m.Key, m.RequestID}); extra != (metadata{}) {
			opts.Metadata, _ = json.Marshal(extra)
		}
		payload := m.Payload
		if payload == nil {
			payload = []byte("{}")
		}
		params = append(params, queue.InsertManyParams{Args: args{kind: m.Handler.Name, payload: payload}, InsertOpts: opts})
	}
	if len(params) == 0 {
		return nil
	}
	_, err := e.client.InsertManyTx(ctx, tx.Of(ctx, e.db), params)
	return err
}
