package gusset

import (
	"time"

	"github.com/bwees/gusset/internal/clock"
)

// Clock says what time it is. Use it and not time.Now, so that a test can move the time. A component asks for it in its
// constructor.
type Clock struct{ source *clock.Clock }

func (c *Clock) Now() time.Time { return c.source.Now() }
