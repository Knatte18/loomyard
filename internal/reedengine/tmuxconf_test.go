// tmuxconf_test.go — tests for the operator tmux config feature's path validation.

package reedengine

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTmuxConfPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	write := func(name string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("set -g @marker on\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	plain := write("tmux.conf")
	bracket := write("a[b].conf")
	spaced := write("a b.conf")
	dollar := write("a$b.conf")

	tests := []struct {
		name    string
		raw     string
		noHome  bool
		want    string
		wantErr string
	}{
		{name: "EmptyValue", raw: "", want: ""},
		{name: "HomeExpansion", raw: "~/tmux.conf", want: plain},
		{name: "HomeExpansionWithoutHome", raw: "~/tmux.conf", noHome: true, wantErr: "~/tmux.conf"},
		{name: "AbsoluteRegularFile", raw: plain, want: plain},
		{name: "RelativePath", raw: "tmux.conf", wantErr: "tmux.conf"},
		{name: "MissingFile", raw: filepath.Join(dir, "missing.conf"), wantErr: filepath.Join(dir, "missing.conf")},
		{name: "Directory", raw: dir, wantErr: dir},
		{name: "BracketInName", raw: bracket, wantErr: bracket},
		{name: "SpaceInName", raw: spaced, wantErr: spaced},
		{name: "DollarInName", raw: dollar, wantErr: dollar},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			home := dir
			if tt.noHome {
				home = ""
			}
			got, err := tmuxConfPath(tt.raw, home)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("tmuxConfPath(%q) error = %v, want none", tt.raw, err)
				}
				if got != tt.want {
					t.Errorf("tmuxConfPath(%q) = %q, want %q", tt.raw, got, tt.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("tmuxConfPath(%q) = %q, want an error", tt.raw, got)
			}
			for _, name := range []string{"tmux_conf", tmuxConfEnv, tt.wantErr} {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("tmuxConfPath(%q) error = %q, want it to name %q", tt.raw, err, name)
				}
			}
		})
	}
}

// TestTmuxConfBootGuard pins the boot guard's chained argv and its refusal of a pin that does not read back off.
// The guard's effect on a real server is pinned in tmuxconf_integration_test.go.
// It swaps the process-global logger output, so it does not run parallel.
func TestTmuxConfBootGuard(t *testing.T) {
	tiergate.Require(t, 0)
	const path = "/home/operator/tmux.conf"
	claimWithPath := "set-option -s @lym_tmux_conf_claimed sourced ; source-file " + path
	claimWithoutPath := "set-option -s @lym_tmux_conf_claimed empty"
	pins := []string{"set-option", "-g", "destroy-unattached", "off", ";", "set-option", "-s", "exit-unattached", "off"}
	withPins := func(head ...string) []string { return append(append([]string{}, head...), pins...) }

	guardEngine := func(t *testing.T) (*Engine, *fakeTmux) {
		t.Helper()
		var logBuf, warnBuf bytes.Buffer
		logger.SetOutput(&logBuf)
		t.Cleanup(func() { logger.SetOutput(logger.DefaultOutput()) })
		e := newTestEngine(t)
		e.warnOut = &warnBuf
		fake := installFakeTmux(t, e)
		fake.answer("show-options", "off\noff\n", nil)
		return e, fake
	}
	// identities scripts display-message to answer each read in turn.
	identities := func(fake *fakeTmux, answers ...string) {
		next := 0
		fake.answerFunc("display-message", func([]string) (string, error) {
			answer := answers[min(next, len(answers)-1)]
			next++
			return answer, nil
		})
	}

	t.Run("BootGuardArgv", func(t *testing.T) {
		tests := []struct {
			name      string
			candidate bool
			path      string
			want      []string
		}{
			{"CandidateWithPath", true, path, withPins("if-shell", "-F", "#{@lym_tmux_conf_claimed}", "", claimWithPath, ";")},
			{"CandidateWithoutPath", true, "", withPins("if-shell", "-F", "#{@lym_tmux_conf_claimed}", "", claimWithoutPath, ";")},
			{"NonCandidate", false, path, pins},
		}
		for _, tt := range tests {
			if got := bootGuardArgv(tt.candidate, tt.path); !slices.Equal(got, tt.want) {
				t.Errorf("%s: bootGuardArgv(%v, %q) = %q, want %q", tt.name, tt.candidate, tt.path, got, tt.want)
			}
		}
	})

	t.Run("PinReadBackNotOffFailsTheBoot", func(t *testing.T) {
		for _, readBack := range []string{"on\noff\n", "off\non\n"} {
			e, fake := guardEngine(t)
			identities(fake, "200 2")
			fake.answer("show-options", readBack, nil)
			if err := e.guardBootSessionLocked("100 1", path); err == nil {
				t.Errorf("guardBootSessionLocked() with read-back %q = nil, want an error", readBack)
			}
		}
	})
}
