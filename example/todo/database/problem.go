package database

import (
	"errors"
	"strings"

	"github.com/bwees/gusset/apperr"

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
	if ant.IsUniqueViolation(err) {
		return apperr.Conflict("this exists already")
	}
	if ant.IsForeignKeyViolation(err) {
		return apperr.Conflict("a different row uses this one, or a row that this one needs does not exist")
	}
	return err
}
