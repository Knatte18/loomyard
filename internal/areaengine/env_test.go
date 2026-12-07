// env_test.go covers the area's and the attach client's allow-listed environments.

package areaengine_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEnv(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	host := []string{
		"PATH=/usr/bin", "GH_TOKEN=secret", "GITHUB_TOKEN=secret", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"XDG_RUNTIME_DIR=/run/user/1000", "SSH_AUTH_SOCK=/run/ssh", "ANTHROPIC_API_KEY=secret", "HOME=/home/u",
		"LYM_LOG_FILE=/host/log", "LYM_TRACE_ID=abc", "LYM_STRAND_NAME=ly:task:driver", "LC_ALL=C", "LYM_LOG_LEVEL=debug",
		"LYM_REED_CLAUDE=/host/claude", "LYM_STATE_HOME=/host/state",
	}
	roots := areaengine.EnvRoots{
		RunDirectory:     "/tmp/lyma-1000-0123abcd/run",
		AreaRoot:         "/tmp/lyma-1000-0123abcd",
		GoBuildCache:     "/h/.lym/area/gocache",
		GoModCache:       "/h/.lym/area/gomodcache",
		HubAreaDirectory: "/h/.lym/area",
		StateHome:        "/home/u/.local/state",
		GitHost:          "github.com",
		LymBinary:        "/opt/lym/bin/lym",
		SSHAgentSocket:   "/run/user/1000/gcr/ssh",
		Path:             "/usr/bin:/opt/lym/bin",
		KeptNames:        []string{"LYM_LOG_LEVEL", "LYM_TRACE"},
		ShellRC:          "/h/.lym/area/shell/bashrc",
	}

	t.Run("AreaEnvKeepsTheAllowListAndSetsTheRoots", func(t *testing.T) {
		t.Parallel()
		want := []string{
			"PATH=/usr/bin:/opt/lym/bin", "HOME=/home/u", "LC_ALL=C", "LYM_LOG_LEVEL=debug",
			"LYM_AREA_SHELL_RC=/h/.lym/area/shell/bashrc",
			"TMPDIR=/tmp/lyma-1000-0123abcd/run", "GOTMPDIR=/tmp/lyma-1000-0123abcd/run", "TMUX_TMPDIR=/tmp/lyma-1000-0123abcd",
			"GOCACHE=/h/.lym/area/gocache", "GOMODCACHE=/h/.lym/area/gomodcache", "LYM_AREA_DIR=/h/.lym/area",
			"LYM_STATE_HOME=/home/u/.local/state",
			"GIT_CONFIG_COUNT=2",
			"GIT_CONFIG_KEY_0=credential.https://github.com.helper", "GIT_CONFIG_VALUE_0=",
			"GIT_CONFIG_KEY_1=credential.https://github.com.helper", "GIT_CONFIG_VALUE_1=!/opt/lym/bin/lym area git-credential",
			"SSH_AUTH_SOCK=/run/user/1000/gcr/ssh",
		}
		if diff := cmp.Diff(want, areaengine.Env(host, roots)); diff != "" {
			t.Errorf("Env() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("NoPathKeepsTheHostsAndNoShellRCIsNamed", func(t *testing.T) {
		t.Parallel()
		bare := roots
		bare.Path, bare.ShellRC = "", ""
		got := areaengine.Env(host, bare)
		if got[0] != "PATH=/usr/bin" {
			t.Errorf("Env() with no PATH of its own starts %q; want the host's PATH=/usr/bin", got[0])
		}
		for _, entry := range got {
			if strings.HasPrefix(entry, "LYM_AREA_SHELL_RC=") {
				t.Errorf("Env() with no rc file holds %q", entry)
			}
		}
	})

	t.Run("TheRootsOverrideTheHostValue", func(t *testing.T) {
		t.Parallel()
		kept := roots
		kept.KeptNames = []string{"LYM_AREA_DIR", "LYM_STATE_HOME"}
		got := areaengine.Env([]string{"LYM_AREA_DIR=/elsewhere", "LYM_STATE_HOME=/elsewhere"}, kept)
		for _, want := range []string{"LYM_AREA_DIR=/h/.lym/area", "LYM_STATE_HOME=/home/u/.local/state"} {
			name, _, _ := strings.Cut(want, "=")
			count := 0
			for _, entry := range got {
				if entry == want {
					count++
				}
				if entry == name+"=/elsewhere" {
					t.Errorf("Env() kept the host's %s: %v", name, got)
				}
			}
			if count != 1 {
				t.Errorf("Env() holds %s %d times; want once", want, count)
			}
		}
	})

	t.Run("ClientEnvKeepsTheTerminalVariablesOnly", func(t *testing.T) {
		t.Parallel()
		want := []string{"LC_ALL=C"}
		if diff := cmp.Diff(want, areaengine.ClientEnv(host)); diff != "" {
			t.Errorf("ClientEnv() mismatch (-want +got):\n%s", diff)
		}
		withTerm := append([]string{"TERM=xterm"}, host...)
		want = []string{"TERM=xterm", "LC_ALL=C"}
		if diff := cmp.Diff(want, areaengine.ClientEnv(withTerm)); diff != "" {
			t.Errorf("ClientEnv(with TERM) mismatch (-want +got):\n%s", diff)
		}
	})
}
