package main

import (
	"github.com/bwees/gusset"
	"github.com/bwees/gusset/web"
)

type Config struct {
	Web      web.Config `envPrefix:"WEB_"`
	Database string     `env:"DATABASE" envDefault:"notes.db"`
}

func New(c Config) gusset.App {
	return gusset.App{
		Modules: []gusset.Module{
			web.Module(c.Web),
			{Name: "notes", Layers: gusset.Layers{
				"controller": {NewNoteController},
				"service":    {NewNoteService},
				"repository": {NewNoteRepository},
				"database":   {Open, NewTables},
			}},
		},
		Rules: gusset.Rules{
			"controller": {"service"},
			"service":    {"repository"},
			"repository": {"database"},
		},
	}
}

func main() { gusset.Main(New) }
