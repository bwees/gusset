package river

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/requestid"
	"github.com/bwees/gusset/internal/tx"

	queue "github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverdatabasesql"
	"github.com/riverqueue/river/riverdriver/riversqlite"
	"github.com/riverqueue/river/rivertype"
)

// args stores the payload as it is, under the handler's own name, so River UI shows real job kinds.
type args struct {
	kind    string
	payload json.RawMessage
}

func (a args) Kind() string                  { return a.kind }
func (a args) MarshalJSON() ([]byte, error)  { return a.payload, nil }
func (a *args) UnmarshalJSON(b []byte) error { a.payload = append([]byte(nil), b...); return nil }

// metadata is what gusset adds to a job of River.
type metadata struct {
	Key       string `json:"gusset_key,omitempty"`
	RequestID string `json:"gusset_request,omitempty"`
}

func metadataOf(job *rivertype.JobRow) (m metadata) {
	_ = json.Unmarshal(job.Metadata, &m) // River has more fields in it
	return m
}

func keyOf(job *rivertype.JobRow) string { return metadataOf(job).Key }

// worker runs the jobs of one handler.
type worker struct {
	queue.WorkerDefaults[args]
	engine  *engine
	handler jobs.Handler
}

func (w *worker) Timeout(*queue.Job[args]) time.Duration { return w.handler.Options.Timeout }

func (w *worker) Work(ctx context.Context, job *queue.Job[args]) error {
	a := jobs.Attempt{Handler: w.handler, Number: job.Attempt, Last: job.Attempt >= job.MaxAttempts, RequestID: metadataOf(job.JobRow).RequestID, Stopping: w.engine.stopping.Load}
	result, err := a.Do(ctx, w.engine.on, func(ctx context.Context) error { return w.engine.run(ctx, w.handler, job) })
	switch result {
	case jobs.Done:
		return nil
	case jobs.Interrupt:
		return queue.JobSnooze(0) // the attempt does not count
	case jobs.GivenUp:
		w.engine.report(context.WithoutCancel(ctx), job.JobRow, err.Error())
		if !a.Last {
			return queue.JobCancel(err)
		}
	}
	return err
}

func (e *engine) run(ctx context.Context, h jobs.Handler, job *queue.Job[args]) error {
	if h.Options.WritesOnce {
		return tx.Run(ctx, e.db, func(ctx context.Context) error {
			if err := e.own(ctx, job); err != nil {
				return err
			}
			if err := h.Run(ctx, job.Args.payload); err != nil {
				return err
			}
			return e.finish(ctx, job)
		})
	}
	// River completes jobs in groups, up to 250 ms later. A test with a stopped clock does not wait for that.
	if err := h.Run(ctx, job.Args.payload); err != nil || keyOf(job.JobRow) == "" && !e.clock.IsStopped() {
		return err
	}
	return tx.Run(ctx, e.db, func(ctx context.Context) error {
		if err := e.own(ctx, job); err != nil {
			return err
		}
		return e.finish(ctx, job)
	})
}

var errReplaced = errors.New("a different attempt replaced this one")

// own locks the job until the end of the transaction, and refuses an old attempt.
// River completes a job without this check: https://github.com/riverqueue/river/issues/1599
func (e *engine) own(ctx context.Context, job *queue.Job[args]) error {
	var state string
	var attempt int
	var at sql.NullTime
	err := tx.Of(ctx, e.db).QueryRowContext(ctx, e.sql("SELECT state, attempt, attempted_at FROM river_job WHERE id = $1")+e.pg(" FOR UPDATE"), job.ID).Scan(&state, &attempt, &at)
	if err != nil {
		return err
	}
	if state != string(rivertype.JobStateRunning) || attempt != job.Attempt || !at.Time.Equal(*job.AttemptedAt) {
		return errReplaced
	}
	return nil
}

func (e *engine) finish(ctx context.Context, job *queue.Job[args]) (err error) {
	if e.sqlite() {
		_, err = queue.JobCompleteTx[*riversqlite.Driver](ctx, tx.Of(ctx, e.db), job)
	} else {
		_, err = queue.JobCompleteTx[*riverdatabasesql.Driver](ctx, tx.Of(ctx, e.db), job)
	}
	if key := keyOf(job.JobRow); err == nil && key != "" {
		err = e.release(ctx, key)
	}
	return err
}

func (e *engine) report(ctx context.Context, job *rivertype.JobRow, message string) {
	e.on.Report(requestid.With(ctx, metadataOf(job).RequestID), jobs.GaveUp{
		ID: strconv.FormatInt(job.ID, 10), Handler: job.Kind, Payload: job.EncodedArgs, Error: message, Attempts: job.Attempt, At: e.clock.Now(),
	})
}

// stoppedTime gives River the time of a test.
type stoppedTime struct{ clock *clock.Clock }

func (t stoppedTime) Now() time.Time { return t.clock.Now() }

func (t stoppedTime) NowOrNil() *time.Time {
	now := t.clock.Now()
	return &now
}

type atOnce struct{ clock *clock.Clock }

func (a atOnce) NextRetry(*rivertype.JobRow) time.Time { return a.clock.Now() }

type retryDelay func(attempt int) time.Duration

func (d retryDelay) NextRetry(job *rivertype.JobRow) time.Time { return time.Now().Add(d(job.Attempt)) }
