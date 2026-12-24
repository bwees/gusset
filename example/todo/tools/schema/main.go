// Command schema writes the next migration file: go run ./tools/schema diff <name>
package main

import (
	"github.com/bwees/gusset/example/todo/schema"

	"github.com/skudra-go/ant/dialect/sqlite"
	"github.com/skudra-go/ant/migrate"
)

func main() { migrate.Main[schema.Tables](sqlite.Dialect, migrate.Config{Dir: "database/migrations"}) }
