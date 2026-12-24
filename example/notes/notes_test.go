package main

import (
	"path/filepath"
	"testing"

	"github.com/bwees/gusset/gussettest"
)

func TestTheWordsOfANote(t *testing.T) {
	a := gussettest.New(t, New, gussettest.Options[Config]{Config: func(c *Config) {
		c.Database = filepath.Join(t.TempDir(), "notes.db")
	}})
	browser := a.Visitor()
	note := browser.Post[Note]("/notes", CreateNote{Text: "Buy milk and bread"})
	a.Settle() // waits for the job

	if got := browser.Get[Note]("/notes/{id}", NoteByID{note.ID}); got.Words != 4 {
		t.Errorf("%d words", got.Words)
	}
	browser.Fails("invalid", "POST", "/notes", CreateNote{})
	browser.Fails("not_found", "GET", "/notes/{id}", NoteByID{99})
}
