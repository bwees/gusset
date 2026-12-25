package pages_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/gussettest"
)

type BackupService struct {
	process *gusset.Process
	next    string // the database that main puts in place
}

type Restore struct{ Backup []byte }

func (s *BackupService) Restore(_ context.Context, in Restore) (gusset.None, error) {
	if err := os.WriteFile(s.next, in.Backup, 0o600); err != nil {
		return gusset.None{}, err
	}
	s.process.Stop()
	return gusset.None{}, nil
}

func TestTheRestoreStopsTheApplication(t *testing.T) {
	a := gussettest.New(t, func(struct{}) gusset.App {
		return gusset.App{Modules: []gusset.Module{{Name: "backups", Layers: gusset.Layers{
			"service": {func(p *gusset.Process) *BackupService {
				return &BackupService{p, filepath.Join(t.TempDir(), "next.db")}
			}},
		}}}}
	})
	if a.StopRequested() {
		t.Error("the application stops before the restore")
	}
	if _, err := a.Get[*BackupService]().Restore(t.Context(), Restore{}); err != nil {
		t.Fatal(err)
	}
	if !a.StopRequested() {
		t.Error("the application does not stop after the restore")
	}
}
