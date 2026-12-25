// Package process has what gusset.Main tells the parts about this process.
package process

import (
	"cmp"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/bwees/gusset/internal/config"
	"github.com/bwees/gusset/internal/jobs"
	"github.com/bwees/gusset/internal/logs"
)

// Settings are the variables that gusset itself reads.
type Settings struct {
	LogLevel       slog.Level    `env:"LOG_LEVEL" envDefault:"info"`
	LogFormat      logs.Format   `env:"LOG_FORMAT" envDefault:"console"`
	MetricsAddress string        `env:"METRICS_ADDRESS"`
	StopDelay      time.Duration `env:"STOP_DELAY" envDefault:"0s"`
	Port           uint16        `env:"PORT"` // the application can have a default
}

const (
	portName    = "PORT"
	defaultPort = 8080
)

// Names are the variables in Settings.
var Names = []string{"LOG_LEVEL", "LOG_FORMAT", "METRICS_ADDRESS", "STOP_DELAY", portName}

// PortOr returns the default port, or the one of the application.
func PortOr(ofApplication uint16) uint16 { return cmp.Or(ofApplication, defaultPort) }

// Describe lists the variables for the command config.
func (s Settings) Describe(portOfApplication uint16) []config.Variable {
	port := PortOr(portOfApplication)
	s.Port = cmp.Or(s.Port, port)
	variables := config.Describe(&s)
	for i := range variables {
		if variables[i].Name == portName {
			variables[i].Default = fmt.Sprint(port)
		}
	}
	return variables
}

// Info is a component, so that each part can ask for it.
type Info struct {
	// Name is the first module that is not a part of gusset.
	Name           string
	Only           jobs.Work
	MetricsAddress string
	StopDelay      time.Duration
	// Port is the variable PORT, or 0.
	Port uint16
	// WebAddress replaces the address of the web server in a test.
	WebAddress string
	// Stop asks for the same stop as SIGTERM.
	Stop func()
}

const (
	noVersion   = "(devel)"
	vcsRevision = "vcs.revision"
)

// Version is the version of the binary, or its commit. Go knows no version for a module without a domain in its name.
func Version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return versionOf(info)
}

func versionOf(info *debug.BuildInfo) string {
	if info.Main.Version != noVersion {
		return info.Main.Version
	}
	for _, s := range info.Settings {
		if s.Key == vcsRevision {
			return s.Value
		}
	}
	return noVersion
}

// Check refuses a wrong value of App.Only.
func (i Info) Check() error {
	switch i.Only {
	case "", jobs.Web, jobs.Background:
		return nil
	}
	return fmt.Errorf("Only is %q. Use %q, %q, or an empty text for both", i.Only, jobs.Web, jobs.Background)
}
