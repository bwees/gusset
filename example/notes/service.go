package main

import (
	"context"
	"strings"

	"github.com/bwees/gusset"
)

// NoteService has the rules, and handles the jobs.
type NoteService struct {
	jobs  *gusset.Jobs
	notes *NoteRepository
}

func NewNoteService(jobs *gusset.Jobs, notes *NoteRepository) *NoteService {
	return &NoteService{jobs, notes}
}

type CreateNote struct {
	Text string `json:"text" minLength:"1" maxLength:"10000"`
}

func (s *NoteService) Create(ctx context.Context, in CreateNote) (Note, error) {
	note, err := s.notes.Create(ctx, in.Text)
	if err != nil {
		return note, err
	}
	return note, s.jobs.Enqueue(ctx, CountWords{NoteID: note.ID})
}

type NoteByID struct {
	ID int64 `path:"id"`
}

func (s *NoteService) Get(ctx context.Context, in NoteByID) (Note, error) {
	return s.notes.Get(ctx, in.ID)
}

// CountWords is a job. It runs in the background, after the response.
type CountWords struct{ NoteID int64 }

func (s *NoteService) RegisterHandlers(h *gusset.Handlers) { h.Job(s.countWords) }

func (s *NoteService) countWords(ctx context.Context, job CountWords) error {
	note, err := s.notes.Get(ctx, job.NoteID)
	if err != nil {
		return err
	}
	return s.notes.SetWords(ctx, note.ID, len(strings.Fields(note.Text)))
}
