// Package gusset builds an application from the constructors of its components, and runs it: HTTP routes, events, jobs,
// schedules and commands. The documentation is in the folder docs/docs of this module. An AI agent starts with the page
// docs/docs/guide/agents.md there: it has the rules, one complete feature and a list of the pages.
package gusset

import (
	"context"
	"log/slog"

	"github.com/bwees/gusset/internal/app"
	"github.com/bwees/gusset/internal/clock"
	"github.com/bwees/gusset/internal/config"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/process"
	"github.com/bwees/gusset/internal/requestid"
)

// App describes an application.
type App struct {
	Modules []Module
	// Rules is optional. Without it, each component can use each other one.
	Rules Rules
	// Only makes this process do only web or only background work. By default, it does both. It needs
	// river.Module(river.Postgres).
	Only Work
}

// Module is a named list of constructors.
type Module struct {
	Name   string
	Layers Layers
}

// Layer is a name that the application gives to a group of components, such as "service".
type Layer string

// Layers has the constructors of a module, by layer.
type Layers map[Layer][]any

// Rules says which layers a layer can use. A layer without a rule can use all layers.
type Rules map[Layer][]Layer

// Work is what a process does. The zero value is everything.
type Work string

const (
	WorkWeb        Work = Work(jobs.Web)
	WorkBackground Work = Work(jobs.Background)
)

// None is the input or the output of a handler that has none.
type None = struct{}

// Spec is for the test kit of gusset. An application does not call it.
func (a App) Spec(configuration any, c *clock.Clock, info process.Info) app.Spec {
	info.Only = jobs.Work(a.Only)
	info.Name = a.name()
	parts, hints := config.Parts(configuration)
	s := app.Spec{Modules: []app.Module{ownModule}, Rules: map[string][]string{}, Values: append(parts, c, info), Hints: hints}
	for _, m := range a.Modules {
		layers := map[string][]any{}
		for layer, constructors := range m.Layers {
			layers[string(layer)] = constructors
		}
		s.Modules = append(s.Modules, app.Module{Name: m.Name, Layers: layers})
	}
	for layer, used := range a.Rules {
		s.Rules[string(layer)] = []string{}
		for _, l := range used {
			s.Rules[string(layer)] = append(s.Rules[string(layer)], string(l))
		}
	}
	return s
}

// name is the first module that is not a part of gusset.
func (a App) name() string {
	for _, m := range a.Modules {
		if _, part := m.Layers[app.PartLayer]; !part {
			return m.Name
		}
	}
	return ""
}

// RequestID returns the ID of the request that began this work, or an empty string.
func RequestID(ctx context.Context) string { return requestid.From(ctx) }

// Secret is a configuration value that never appears in a log, an error or JSON.
type Secret string

const hidden = "[hidden]"

func (Secret) String() string               { return hidden }
func (Secret) GoString() string             { return hidden }
func (Secret) LogValue() slog.Value         { return slog.StringValue(hidden) }
func (Secret) MarshalText() ([]byte, error) { return []byte(hidden), nil }

// Reveal returns the value.
func (s Secret) Reveal() string { return string(s) }
