// Package clock has the time of an application.
package clock

import "time"

// Clock gives the real time. In a test, it can give a time that stands still.
type Clock struct{ stopped func() time.Time }

// Stopped makes a clock that asks now. No part of gusset waits for real time with this clock.
func Stopped(now func() time.Time) *Clock { return &Clock{stopped: now} }

func (c *Clock) Now() time.Time {
	if c.IsStopped() {
		return c.stopped()
	}
	return time.Now()
}

func (c *Clock) IsStopped() bool { return c.stopped != nil }
