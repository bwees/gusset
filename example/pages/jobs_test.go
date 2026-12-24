// Package pages_test has the code of the pages that the todo application does not need.
package pages_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/river"
	"github.com/bwees/gusset/web"

	_ "github.com/ncruces/go-sqlite3/driver"
)

type MailSummary struct {
	UserID int64 `json:"userId"`
}

type CloseProject struct {
	ProjectID int64 `json:"projectId"`
}

type SendToCalendar struct {
	ProjectID int64  `json:"projectId"`
	Change    string `json:"change"`
}

// OrderKey keeps the changes of one project in the order of the commits.
func (j SendToCalendar) OrderKey() string { return fmt.Sprintf("project:%d", j.ProjectID) }

type ReportService struct {
	jobs *gusset.Jobs
	log  *gussettest.Calls[string]
}

func (s *ReportService) RegisterHandlers(h *gusset.Handlers) {
	h.Job(s.mailSummary)
	h.Job(s.closeProject, gusset.HandlerOptions{WritesOnce: true})
	h.Job(s.sendToCalendar)
	h.Event(s.handlerGaveUp)
	h.Schedule("@every 10m", s.refresh)
	h.ScheduleFunc(s.summaryTimes, s.mailSummaries)
	h.Run(s.readInbox)
	h.Run(s.readSensors, gusset.RunOptions{EachProcess: true})
}

func (s *ReportService) changed(ctx context.Context, user int64) error {
	return s.jobs.Enqueue(ctx, MailSummary{UserID: user}, gusset.EnqueueOptions{Delay: 5 * time.Minute, Unique: true})
}

func (s *ReportService) mailSummary(_ context.Context, job MailSummary) error {
	return s.log.Record(fmt.Sprintf("summary for %d", job.UserID))
}

func (s *ReportService) closeProject(context.Context, CloseProject) error {
	return s.log.Record("closed")
}

func (s *ReportService) sendToCalendar(_ context.Context, job SendToCalendar) error {
	if job.Change == "" {
		return gusset.GiveUp(fmt.Errorf("the project %d has no change", job.ProjectID))
	}
	return s.log.Record("calendar: " + job.Change)
}

func (s *ReportService) handlerGaveUp(_ context.Context, e gusset.GaveUp) error {
	return s.log.Record(e.Handler + " gave up: " + e.Error)
}

func (s *ReportService) refresh(context.Context) error       { return nil }
func (s *ReportService) mailSummaries(context.Context) error { return s.log.Record("all summaries") }

// summaryTimes is Monday at 13:00. An administrator can change it.
func (s *ReportService) summaryTimes(context.Context) (string, error) { return "0 13 * * 1", nil }

func (s *ReportService) readInbox(ctx context.Context) error   { <-ctx.Done(); return nil }
func (s *ReportService) readSensors(ctx context.Context) error { <-ctx.Done(); return nil }

type reports struct {
	Web  web.Config `envPrefix:"WEB_"`
	File string     `env:"FILE"`
}

func TestJobsOfThePages(t *testing.T) {
	log := &gussettest.Calls[string]{}
	a := gussettest.New(t, func(c reports) gusset.App {
		return gusset.App{Modules: []gusset.Module{web.Module(c.Web), river.Module(river.SQLite), {Name: "reports", Layers: gusset.Layers{
			"service":  {func(jobs *gusset.Jobs) *ReportService { return &ReportService{jobs, log} }},
			"database": {func(c reports) (*sql.DB, error) { return sql.Open("sqlite3", "file:"+c.File+"?_txlock=immediate") }},
		}}}}
	}, gussettest.Options[reports]{Config: func(c *reports) { c.File = filepath.Join(t.TempDir(), "reports.db") }})
	s, ctx := a.Get[*ReportService](), t.Context()

	if err := errors.Join(s.changed(ctx, 1), s.changed(ctx, 1), s.changed(ctx, 2)); err != nil {
		t.Fatal(err)
	}
	a.Advance(5 * time.Minute)
	a.Enqueue(CloseProject{ProjectID: 1})
	a.Enqueue(SendToCalendar{ProjectID: 1, Change: "new date"})
	a.Advance(time.Hour) // from 12:05 to 13:05
	got := log.All()
	slices.Sort(got)
	if want := []string{"all summaries", "calendar: new date", "closed", "summary for 1", "summary for 2"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}

	if err := s.jobs.Enqueue(ctx, SendToCalendar{ProjectID: 3}); err != nil {
		t.Fatal(err)
	}
	if got := a.GaveUp(); len(got) != 1 || got[0].Attempts != 1 {
		t.Errorf("gave up: %v", got)
	}
	if got := log.All(); got[len(got)-1] != "pages_test.SendToCalendar gave up: the project 3 has no change" {
		t.Errorf("got %q", got)
	}
	if err := forgetOldest(ctx, s.jobs); err != nil {
		t.Error(err)
	}
	if err := s.jobs.RunSchedule(ctx, "pages_test.ReportService.mailSummaries"); err != nil {
		t.Error(err)
	}
}

func forgetOldest(ctx context.Context, jobs *gusset.Jobs) error {
	list, err := jobs.GaveUp(ctx) // the newest first
	if err != nil || len(list) == 0 {
		return errors.Join(err, apperr.NotFound("nothing gave up"))
	}
	return jobs.Forget(ctx, list[len(list)-1].ID)
}
