package repositories

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/example/todo/config"
	"github.com/bwees/gusset/example/todo/schema"
)

// AttachmentRepository keeps the files of tasks on the disk.
type AttachmentRepository struct{ folder string }

func NewAttachmentRepository(c config.Config) *AttachmentRepository {
	return &AttachmentRepository{folder: filepath.Join(c.DataDir, "attachments")}
}

func (r *AttachmentRepository) OnStart(context.Context) error { return os.MkdirAll(r.folder, 0o700) }

func (r *AttachmentRepository) path(task schema.TaskID) string {
	return filepath.Join(r.folder, task.String())
}

// Save replaces the file only after it has all of content.
func (r *AttachmentRepository) Save(task schema.TaskID, content io.Reader) error {
	file, err := os.CreateTemp(r.folder, "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = io.Copy(file, content)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), r.path(task))
}

func (r *AttachmentRepository) Open(task schema.TaskID) (*os.File, error) {
	file, err := os.Open(r.path(task))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, apperr.NotFound("the task has no attachment")
	}
	return file, err
}
