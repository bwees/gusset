package gusset

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"text/tabwriter"

	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/command"
	"github.com/bwees/gusset/internal/config"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/logs"
	"github.com/bwees/gusset/internal/process"
)

const (
	serveCommand   = "serve"
	helpCommand    = "help"
	configCommand  = "config"
	migrateCommand = "migrate"
	owner          = "gusset"
)

func newCommands() *command.Set {
	s := &command.Set{Program: program()}
	s.Add(command.Command{Name: serveCommand, Help: "Run the application", Owner: owner})
	s.Add(command.Command{Name: helpCommand, Help: "Show this list", Owner: owner})
	s.Add(command.Command{Name: configCommand, Help: "Show the variables, their values and their defaults", Owner: owner})
	s.Add(command.Command{Name: migrateCommand, Help: "Change the tables of the database and stop", Owner: owner})
	return s
}

func program() string { return filepath.Base(os.Args[0]) }

// Main reads the configuration C from the environment, builds the application and runs the command in os.Args. Without a
// command, it runs the application until SIGINT, SIGTERM or a call of Process.Stop. Then it returns, and everything is closed.
func Main[C any](build func(C) App) {
	var c C
	if err := run(&c, func(clk *clock.Clock, i process.Info) app.Spec { return build(c).Spec(c, clk, i) }); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(configuration any, spec func(*clock.Clock, process.Info) app.Spec) error {
	name, args := serveCommand, os.Args[1:]
	if len(args) > 0 {
		name, args = args[0], args[1:]
	}
	var settings process.Settings
	vars := config.Environment()
	if err := errors.Join(config.Load(&settings, vars), config.Load(configuration, vars, process.Names...)); err != nil {
		if name != helpCommand || config.ForTest(configuration, func() {}) != nil { // a person without a configuration needs help
			return fmt.Errorf("the configuration is not correct:\n%w", err)
		}
	}
	slog.SetDefault(slog.New(logs.New(os.Stderr, settings.LogFormat, settings.LogLevel)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal ends the process at once
	a, err := app.New(spec(&clock.Clock{}, process.Info{MetricsAddress: settings.MetricsAddress, StopDelay: settings.StopDelay, Port: settings.Port, Stop: stop}))
	if err != nil {
		return err
	}
	if name == serveCommand {
		return serve(ctx, a)
	}
	return errors.Join(runCommand(ctx, a, configuration, settings, name, args), a.Stop(context.WithoutCancel(ctx)))
}

func serve(ctx context.Context, a *app.App) error {
	slog.InfoContext(ctx, "start", "program", program(), "version", process.Version())
	if err := a.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	slog.InfoContext(ctx, "stop")
	return a.Stop(context.WithoutCancel(ctx))
}

func runCommand(ctx context.Context, a *app.App, configuration any, settings process.Settings, name string, args []string) error {
	set, _ := app.Find[*command.Set](a)
	switch name {
	case helpCommand:
		return set.Help(os.Stdout)
	case configCommand:
		var port uint16
		if web, found := app.Find[interface{ ConfiguredPort() uint16 }](a); found {
			port = web.ConfiguredPort()
		}
		return showConfig(os.Stdout, append(settings.Describe(port), config.Describe(configuration)...))
	case migrateCommand:
		return a.Migrate(ctx)
	}
	return set.Run(jobs.InCommand(ctx), name, args, os.Stdout)
}

func showConfig(out io.Writer, variables []config.Variable) error {
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "VARIABLE\tVALUE\tDEFAULT")
	for _, v := range variables {
		fmt.Fprintf(table, "%s\t%s\t%s\n", v.Name, v.Value, v.Default)
	}
	return table.Flush()
}
