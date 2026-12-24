package process

import (
	"runtime/debug"
	"testing"
)

func TestTheVersionOfAModuleWithoutADomain(t *testing.T) {
	commit := []debug.BuildSetting{{Key: vcsRevision, Value: "3ba989b"}}
	for want, info := range map[string]*debug.BuildInfo{
		"v1.2.0":  {Main: debug.Module{Version: "v1.2.0"}, Settings: commit},
		"3ba989b": {Main: debug.Module{Version: noVersion}, Settings: commit},
		noVersion: {Main: debug.Module{Version: noVersion}},
	} {
		if got := versionOf(info); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
