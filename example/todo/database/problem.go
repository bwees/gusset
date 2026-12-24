package database

import (
	"errors"
	"strings"

	"github.com/bwees/gusset/apperr"

	"github.com/ncruces/go-sqlite3"
	"github.com/skudra-go/ant"
)

// Problem changes an expected error of a query to one that a client can see. Other errors stay as they are.
func Problem(err error) error {
	if missing, ok := errors.AsType[*ant.NotFoundError](err); ok {
		return apperr.NotFound("%s not found", strings.ToLower(missing.Model))
	}
	if errors.Is(err, ant.ErrCursor) {
		return apperr.InvalidField("cursor", "is not a cursor of this list")
	}
	if failed, ok := errors.AsType[*sqlite3.Error](err); ok {
		switch failed.ExtendedCode() {
		case sqlite3.CONSTRAINT_UNIQUE, sqlite3.CONSTRAINT_PRIMARYKEY:
			return apperr.Conflict("this exists already")
		case sqlite3.CONSTRAINT_FOREIGNKEY:
			return apperr.Conflict("a different row uses this one, or a row that this one needs does not exist")
		}
	}
	return err
}
