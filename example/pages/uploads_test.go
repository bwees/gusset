package pages_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"uuid"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/gussettest"
	"github.com/bwees/gusset/uploads"
	"github.com/bwees/gusset/web"
)

const maxFile = 5 << 30

type StartFile struct {
	TaskID int64  `path:"id"`
	Name   string `query:"name" required:"true" maxLength:"200"`
	Size   int64  `header:"Upload-Length"`
	User   CurrentUser
}

// NewFile stays with the upload.
type NewFile struct {
	ID     string `json:"id"`
	TaskID int64  `json:"taskId"`
	Name   string `json:"name"`
}

type UploadService struct {
	folder string
	files  *fileRepository
}

// Start runs before the first byte.
func (s *UploadService) Start(ctx context.Context, in StartFile) (NewFile, error) {
	if in.Size > s.files.FreeSpace(ctx) {
		return NewFile{}, apperr.TooLarge("there is no space for this file")
	}
	return NewFile{ID: uuid.New().String(), TaskID: in.TaskID, Name: in.Name}, nil
}

// Save gets the complete file. A second call finds the row of the first one.
func (s *UploadService) Save(ctx context.Context, file NewFile, path string) error {
	if err := s.files.CreateOnce(ctx, file); err != nil {
		return err
	}
	return os.Rename(path, filepath.Join(s.folder, file.ID))
}

type fileRepository struct{ rows map[string]NewFile }

func (r *fileRepository) FreeSpace(context.Context) int64 { return 1000 }
func (r *fileRepository) CreateOnce(_ context.Context, file NewFile) error {
	r.rows[file.ID] = file
	return nil
}

type FileController struct{ files *UploadService }

func (c *FileController) RegisterRoutes(r *web.Router) {
	r.Uploads("/tasks/{id}/files", c.files.Start, c.files.Save, nil, web.Route{
		Access:  web.Needs(TaskWrite),
		MaxBody: maxFile,
	})
}

type FilesConfig struct {
	Web     web.Config     `envPrefix:"WEB_"`
	Uploads uploads.Config `envPrefix:"UPLOAD_"`
	Folder  string         `env:"FOLDER" envDefault:"data/files"`
}

func NewFilesApp(c FilesConfig) gusset.App {
	todo := gusset.Module{Name: "todo", Layers: gusset.Layers{"all": {
		func() *SignIn { return &SignIn{} },
		func() *UploadService { return &UploadService{c.Folder, &fileRepository{map[string]NewFile{}}} },
		func(files *UploadService) *FileController { return &FileController{files} },
	}}}
	return gusset.App{
		Modules: []gusset.Module{todo, web.Module(c.Web), uploads.Module(c.Uploads)},
	}
}

func TestAnUploadOfThePages(t *testing.T) {
	folder := t.TempDir()
	a := gussettest.New(t, NewFilesApp, gussettest.Options[FilesConfig]{Config: func(c *FilesConfig) {
		c.Folder, c.Uploads.Dir = folder, filepath.Join(folder, "uploads")
	}})
	ann := a.Visitor().With("Authorization", "Bearer session-of-ann").With("Tus-Resumable", "1.0.0")

	begin := httptest.NewRequest(http.MethodPost, "/api/tasks/7/files?name=plan.txt", nil)
	begin.Header.Set("Upload-Length", "8")
	address := ann.Send(begin).Header().Get("Location")

	part := httptest.NewRequest(http.MethodPatch, address, strings.NewReader("the plan"))
	part.Header.Set("Upload-Offset", "0")
	part.Header.Set("Content-Type", "application/offset+octet-stream")
	if got := ann.Send(part); got.Code != http.StatusNoContent {
		t.Fatal(got.Code, got.Body)
	}

	for id, file := range a.Get[*UploadService]().files.rows {
		content, err := os.ReadFile(filepath.Join(folder, id))
		if string(content) != "the plan" || file.Name != "plan.txt" {
			t.Errorf("%q, %v, %v", content, file, err)
		}
	}
	begin.Header.Set("Upload-Length", "2000")
	if got := ann.Send(begin); got.Code != http.StatusRequestEntityTooLarge {
		t.Error(got.Code)
	}
}
