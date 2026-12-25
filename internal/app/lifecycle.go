package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
)

type (
	migrates interface {
		Migrate(ctx context.Context) error
	}
	starts interface {
		OnStart(ctx context.Context) error
	}
	stops interface {
		OnStop(ctx context.Context) error
	}
)

// lifecycle has the methods that this package calls itself. Close is not here, because an application can use this name for
// a different method.
var lifecycle = []Method{Calls(func(migrates) {}), Calls(func(starts) {}), Calls(func(stops) {})}

type hook func(ctx context.Context) error

// step has a stop that runs only if its start had no error.
type step struct{ start, stop hook }

// arrange finds the methods of the lifecycle, in the order of the components.
func (a *App) arrange(parts []Part) {
	for _, c := range a.components {
		if v, ok := c.value.(migrates); ok {
			a.migrations = append(a.migrations, named(v, "Migrate", v.Migrate))
		}
		var s step
		if v, ok := c.value.(starts); ok {
			s.start = named(v, "OnStart", v.OnStart)
		}
		if v, ok := c.value.(stops); ok {
			s.stop = named(v, "OnStop", v.OnStop)
		}
		a.steps = append(a.steps, s)
	}
	for _, p := range parts {
		if g, ok := p.(Guard); ok {
			a.guards = append(a.guards, g)
		}
		a.steps = append(a.steps, step{p.Start, p.Stop})
	}
}

func named(component any, method string, h hook) hook {
	return func(ctx context.Context) error {
		if err := h(ctx); err != nil {
			return fmt.Errorf("%s.%s: %w", short(reflect.TypeOf(component)), method, err)
		}
		return nil
	}
}

// Migrate calls only the Migrate methods. After an error, the application is already stopped.
func (a *App) Migrate(ctx context.Context) error {
	if err := a.migrate(ctx); err != nil {
		return errors.Join(err, a.Stop(context.WithoutCancel(ctx)))
	}
	return nil
}

func (a *App) migrate(ctx context.Context) error {
	for _, g := range a.guards {
		after, err := g.BeforeMigrate(ctx)
		if err != nil {
			return err
		}
		defer after()
	}
	for _, migrate := range a.migrations {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := migrate(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Start calls Migrate and OnStart, and then starts the parts. After an error, the application is already stopped. The end of ctx
// is not an error, but the application is then also stopped.
func (a *App) Start(ctx context.Context) error {
	err := a.start(ctx)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		err = nil
	}
	return errors.Join(err, a.Stop(context.WithoutCancel(ctx)))
}

func (a *App) start(ctx context.Context) error {
	if err := a.migrate(ctx); err != nil {
		return err
	}
	for _, s := range a.steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.start != nil {
			if err := s.start(ctx); err != nil {
				return err
			}
		}
		a.started++
	}
	return nil
}

// Stop stops what runs, in the opposite order, and closes the components. It is also for an application that did not start.
func (a *App) Stop(ctx context.Context) error {
	var errs []error
	for _, s := range slices.Backward(a.steps[:a.started]) {
		if s.stop != nil {
			errs = append(errs, s.stop(ctx))
		}
	}
	a.started = 0
	return errors.Join(append(errs, a.close())...)
}

// close closes each component that has no OnStop, such as *sql.DB.
func (a *App) close() error {
	var errs []error
	for _, c := range slices.Backward(a.components) {
		_, stopsItself := c.value.(stops)
		if closer, ok := c.value.(io.Closer); ok && !stopsItself && !a.closed {
			errs = append(errs, named(closer, "Close", func(context.Context) error { return closer.Close() })(context.Background()))
		}
	}
	a.closed = true
	return errors.Join(errs...)
}
