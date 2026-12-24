// Package command runs the commands of the application binary.
package command

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"reflect"
	"strings"
)

const (
	argTag     = "arg"
	flagTag    = "flag"
	helpTag    = "help"
	defaultTag = "default"
	nameWidth  = 16
)

// Command is one word after the name of the binary.
type Command struct {
	Name, Help string
	Run        func(ctx context.Context, args []string, out io.Writer) error
	// Owner is the component that added it.
	Owner string
}

// Set has the commands of one application.
type Set struct {
	Program string
	all     []Command
	errs    []error
}

// Add stores a mistake for Check.
func (s *Set) Add(c Command) {
	if other, exists := s.find(c.Name); exists {
		s.errs = append(s.errs, fmt.Errorf("command %q exists two times: %s, %s. Rename one", c.Name, other.Owner, c.Owner))
	}
	s.all = append(s.all, c)
}

// AddInput is Add for a command with a struct that Parse fills.
func (s *Set) AddInput(in reflect.Type, c Command) {
	if err := checkInput(c.Name, in); err != nil {
		s.errs = append(s.errs, err)
	}
	s.Add(c)
}

func (s *Set) Check() error { return errors.Join(s.errs...) }

func (s *Set) find(name string) (Command, bool) {
	for _, c := range s.all {
		if c.Name == name {
			return c, true
		}
	}
	return Command{}, false
}

// Run runs the command with this name.
func (s *Set) Run(ctx context.Context, name string, args []string, out io.Writer) error {
	c, exists := s.find(name)
	if !exists {
		return fmt.Errorf("unknown command %q. Run %q", name, s.Program+" help")
	}
	if c.Run == nil {
		return fmt.Errorf("command %q works only in the binary", name)
	}
	if err := c.Run(ctx, args, out); !errors.Is(err, flag.ErrHelp) {
		return err
	}
	return nil
}

// Help lists all commands.
func (s *Set) Help(out io.Writer) error {
	text := "Commands:\n"
	for _, c := range s.all {
		text += fmt.Sprintf("  %-*s %s\n", nameWidth, c.Name, c.Help)
	}
	_, err := io.WriteString(out, text)
	return err
}

// Parse fills in, a struct, from the arguments of a command.
func Parse(name string, args []string, in reflect.Value, out io.Writer) error {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(out)
	usage := name + " [flags]"
	var positions []reflect.Value
	for f, v := range in.Fields() {
		if arg := f.Tag.Get(argTag); arg != "" {
			positions, usage = append(positions, v), usage+" <"+arg+">"
		}
		key, help := f.Tag.Get(flagTag), f.Tag.Get(helpTag)
		if key == "" {
			continue
		}
		switch p := v.Addr().Interface().(type) {
		case *string:
			flags.StringVar(p, key, f.Tag.Get(defaultTag), help)
		case *bool:
			flags.BoolVar(p, key, false, help)
		case *int:
			flags.IntVar(p, key, 0, help)
		}
	}
	flags.Usage = func() { fmt.Fprintln(out, "Usage:", usage); flags.PrintDefaults() }
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != len(positions) {
		flags.Usage()
		return fmt.Errorf("%s: wrong number of arguments. Want %d, got %d", name, len(positions), flags.NArg())
	}
	for i, v := range positions {
		v.SetString(flags.Arg(i))
	}
	return nil
}

// checkInput finds a field that Parse cannot fill.
func checkInput(name string, in reflect.Type) error {
	if in.Kind() != reflect.Struct {
		return fmt.Errorf("command %q: the input %s must be a struct", name, in)
	}
	for f := range in.Fields() {
		field := in.String() + "." + f.Name
		switch hasArg, hasFlag := f.Tag.Get(argTag) != "", f.Tag.Get(flagTag) != ""; {
		case hasArg == hasFlag:
			return fmt.Errorf("command %q: %s needs exactly one of the tags arg and flag", name, field)
		case hasArg && f.Type.Kind() != reflect.String:
			return fmt.Errorf("command %q: %s has the tag arg, so it must be a string", name, field)
		case hasFlag && f.Type != reflect.TypeFor[string]() && f.Type != reflect.TypeFor[bool]() && f.Type != reflect.TypeFor[int]():
			return fmt.Errorf("command %q: %s has the tag flag, so it must be a string, a bool or an int", name, field)
		}
	}
	return nil
}

// Print writes a string as text, and each other result as JSON. An empty struct is no result.
func Print(out io.Writer, result any) error {
	switch v := result.(type) {
	case struct{}:
		return nil
	case string:
		_, err := fmt.Fprintln(out, strings.TrimSuffix(v, "\n"))
		return err
	}
	content, err := json.Marshal(result, jsontext.Multiline(true))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s\n", content)
	return err
}
