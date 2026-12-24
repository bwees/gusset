package gusset

import (
	"context"
	"io"
	"reflect"

	"github.com/bwees/gusset/internal/command"
)

// Commands are the commands of the application binary, for a person who operates it. A component gets it in
// RegisterCommands.
type Commands struct {
	set   *command.Set
	owner string
}

// Add binds a command to a handler. The fields of In with the tag arg or flag come from the command line.
func (c *Commands) Add[In, Out any](name, help string, fn func(context.Context, In) (Out, error)) {
	c.set.AddInput(reflect.TypeFor[In](), command.Command{Name: name, Help: help, Owner: c.owner, Run: func(ctx context.Context, args []string, out io.Writer) error {
		var in In
		if err := command.Parse(name, args, reflect.ValueOf(&in).Elem(), out); err != nil {
			return err
		}
		result, err := fn(ctx, in)
		if err != nil {
			return err
		}
		return command.Print(out, result)
	}})
}
