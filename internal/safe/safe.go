// Package safe calls code of the application.
package safe

import (
	"fmt"
	"runtime/debug"
)

// Call turns a panic in fn into an error with its stack.
func Call(fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	return fn()
}
