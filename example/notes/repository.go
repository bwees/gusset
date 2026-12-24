package main

import (
	"context"
	"database/sql"
	"errors"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
)

type Note struct {
	ID    int64  `json:"id"`
	Text  string `json:"text"`
	Words int    `json:"words"`
}

// NoteRepository reads and writes the table.
type NoteRepository struct{ db *sql.DB }

func NewNoteRepository(db *sql.DB) *NoteRepository { return &NoteRepository{db} }

func (r *NoteRepository) Create(ctx context.Context, text string) (Note, error) {
	note := Note{Text: text}
	err := gusset.Conn(ctx, r.db).QueryRowContext(ctx, "INSERT INTO notes (text) VALUES (?) RETURNING id", text).Scan(&note.ID)
	return note, err
}

func (r *NoteRepository) Get(ctx context.Context, id int64) (Note, error) {
	note := Note{ID: id}
	err := gusset.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT text, words FROM notes WHERE id = ?", id).Scan(&note.Text, &note.Words)
	if errors.Is(err, sql.ErrNoRows) {
		err = apperr.NotFound("note %d not found", id)
	}
	return note, err
}

func (r *NoteRepository) SetWords(ctx context.Context, id int64, words int) error {
	_, err := gusset.Conn(ctx, r.db).ExecContext(ctx, "UPDATE notes SET words = ? WHERE id = ?", words, id)
	return err
}
