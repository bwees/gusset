package database

import (
	"path/filepath"
	"testing"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/example/todo/config"

	"github.com/skudra-go/ant/migrate"
)

func TestTheMigrationsMakeTheTablesOfTheModels(t *testing.T) {
	pool, err := Open(config.DB{File: filepath.Join(t.TempDir(), "todo.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	db, err := New(pool, &gusset.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	files := migrate.Config{FS: migrations, Dir: "migrations"}
	if err := migrate.Check(t.Context(), db.tables, files); err != nil {
		t.Error(err)
	}
	if err := migrate.Drift(t.Context(), db.tables, files); err != nil {
		t.Error(err)
	}
}
