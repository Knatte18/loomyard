//go:build linux

// tmuxconf_integration_test.go checks what a `reed.tmux_conf` operator config can and cannot change on reed's server.
// It also drives serverIdentityLocked and guardBootSessionLocked.
// It is linux-only because the status bar's session row is expanded for a client attached through the pty harness.

package reedengine

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// writeTmuxConf writes an operator tmux config with the given lines into a temp directory and returns its path.
func writeTmuxConf(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "operator.conf")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write operator tmux config: %v", err)
	}
	return path
}

// tmuxConfEngine builds the engine of worktree under hubDir with reed.tmux_conf set to confPath.
// It captures the engine's warnings.
func tmuxConfEngine(t *testing.T, hubDir, worktree, confPath string) (*Engine, *bytes.Buffer) {
	t.Helper()
	e := newHubEngine(t, hubDir, worktree, func(cfg *Config) { cfg.TmuxConf = confPath })
	var warnings bytes.Buffer
	e.warnOut = &warnings
	return e, &warnings
}

// optionValue reads one option of e's server through show-options, with the scope flags given.
func optionValue(t *testing.T, e *Engine, args ...string) string {
	t.Helper()
	out, err := e.tmux.output(append([]string{"show-options"}, args...)...)
	if err != nil {
		t.Fatalf("show-options %v: %v", args, err)
	}
	return strings.TrimSpace(out)
}

// sessionOption reads one option of e's own session.
func sessionOption(t *testing.T, e *Engine, option string) string {
	t.Helper()
	return optionValue(t, e, "-qv", "-t", exactSessionWindowTarget(e.SessionName()), option)
}

// bootConcurrently runs Up on every engine at once, registers the shared key afterwards, and returns each Up's error.
func bootConcurrently(t *testing.T, engines ...*Engine) []error {
	t.Helper()
	errs := make([]error, len(engines))
	var wg sync.WaitGroup
	for i, e := range engines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.Up()
		}()
	}
	wg.Wait()
	tmuxkit.KillOnCleanup(t, engines[0].cfg.Tmux, engines[0].Socket())
	return errs
}

// TestServerIdentityLocked pins that the identity is what the running server prints for its pid and start time, trimmed.
// It is empty when no server runs on the engine's socket.
func TestServerIdentityLocked(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	t.Run("TrimmedIdentityOfTheRunningServer", func(t *testing.T) {
		t.Parallel()
		e := newSharedServerEngine(t)
		want := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "#{pid} #{start_time}"))

		got := e.serverIdentityLocked()

		if got != want || len(strings.Fields(got)) != 2 {
			t.Errorf("serverIdentityLocked() = %q, want the server's trimmed pid and start time %q", got, want)
		}
	})

	t.Run("EmptyWhenNoServerRuns", func(t *testing.T) {
		t.Parallel()
		e := newHubEngine(t, t.TempDir(), "worktree", nil)
		if got := e.serverIdentityLocked(); got != "" {
			t.Errorf("serverIdentityLocked() with no server = %q, want empty", got)
		}
	})
}

// TestGuardBootSessionLocked pins the boot guard's claim and its refusal against a real server.
func TestGuardBootSessionLocked(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	t.Run("CandidacyFollowsTheServerIdentity", func(t *testing.T) {
		tests := []struct {
			name string
			// before maps the server's live identity to the identity read before the spawn.
			before        func(live string) string
			wantCandidate bool
		}{
			{"IdentityChanged", func(string) string { return "0 0" }, true},
			{"NoServerSeenBefore", func(string) string { return "" }, true},
			{"JoinedTheSeenServer", func(live string) string { return live }, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				conf := writeTmuxConf(t, "set -g @operator_marker yes")
				e := newOwnServerEngine(t)
				live := e.serverIdentityLocked()
				fake := recordTmuxCalls(t, e)

				if err := e.guardBootSessionLocked(tt.before(live), conf); err != nil {
					t.Fatalf("guardBootSessionLocked() = %v, want nil", err)
				}

				firstVerb, wantMarker := "set-option", ""
				if tt.wantCandidate {
					firstVerb, wantMarker = "if-shell", "yes"
				}
				claim := "set-option -s " + tmuxConfClaimedOption + " sourced ; source-file " + conf
				calls := fake.ArgvFor(firstVerb)
				if len(calls) != 1 || slices.Contains(calls[0], claim) != tt.wantCandidate {
					t.Errorf("%s calls = %q, want one call carrying the claim: %v", firstVerb, calls, tt.wantCandidate)
				}
				if got := optionValue(t, e, "-gqv", "@operator_marker"); got != wantMarker {
					t.Errorf("@operator_marker = %q, want %q: the file is sourced only by a candidate boot", got, wantMarker)
				}
			})
		}
	})

	t.Run("AnotherSessionKeepsTheServerWhenTheBootSessionIsGone", func(t *testing.T) {
		t.Parallel()
		const conf = "/home/operator/tmux.conf"
		e := newOwnServerEngine(t)
		identity := e.serverIdentityLocked()
		if err := e.tmux.run("new-session", "-d", "-s", "other"); err != nil {
			t.Fatalf("new-session other: %v", err)
		}
		if err := e.tmux.run("kill-session", "-t", exactSessionTarget(e.SessionName())); err != nil {
			t.Fatalf("kill-session: %v", err)
		}
		fake := recordTmuxCalls(t, e)

		err := e.guardBootSessionLocked(identity, conf)

		if err == nil {
			t.Fatal("guardBootSessionLocked() = nil, want an error for the vanished session")
		}
		for _, want := range []string{"tmux_conf", tmuxConfEnv, conf} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to name %q", err, want)
			}
		}
		if got := fake.Count("kill-server"); got != 0 {
			t.Errorf("kill-server calls = %d, want none while another session remains", got)
		}
		listed, listErr := ListSessions(e.cfg.Tmux, e.Socket())
		if listErr != nil || !slices.Equal(listed, []string{"other"}) {
			t.Errorf("ListSessions = %v, %v; want only the other session on the surviving server", listed, listErr)
		}
	})
}

// TestBoot_TmuxConf boots reed with an operator file named by reed.tmux_conf, each time into a server reed starts itself.
func TestBoot_TmuxConf(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	t.Run("FileOptionsStandOnTheServer", func(t *testing.T) {
		conf := writeTmuxConf(t, "set -g @operator_marker yes", "set -g prefix C-a", "set -g escape-time 7")
		e, _ := tmuxConfEngine(t, t.TempDir(), "worktree", conf)
		if err := bootOwnServer(t, e); err != nil {
			t.Fatalf("Up(): %v", err)
		}
		for option, want := range map[string]string{"@operator_marker": "yes", "prefix": "C-a", "escape-time": "7"} {
			if got := optionValue(t, e, "-gqv", option); got != want {
				t.Errorf("%s = %q, want %q", option, got, want)
			}
		}
	})

	t.Run("ReedsPinsAndTheTwoGuardsWin", func(t *testing.T) {
		conf := writeTmuxConf(t,
			"set -g mouse off",
			"set -g remain-on-exit off",
			"set -g default-command /bin/false",
			"set -g exit-unattached on",
			"set -g destroy-unattached on",
		)
		hubDir := t.TempDir()
		first, _ := tmuxConfEngine(t, hubDir, "first", conf)
		if err := bootOwnServer(t, first); err != nil {
			t.Fatalf("Up(): %v", err)
		}
		wantShell, err := ResolveShellPath(first.cfg.Shell)
		if err != nil {
			t.Fatalf("ResolveShellPath: %v", err)
		}
		for option, want := range map[string]string{"mouse": first.cfg.Mouse, "remain-on-exit": "on", "destroy-unattached": "off"} {
			if got := optionValue(t, first, "-gqv", option); got != want {
				t.Errorf("global %s = %q, want %q", option, got, want)
			}
		}
		if got := optionValue(t, first, "-sqv", "exit-unattached"); got != "off" {
			t.Errorf("exit-unattached = %q, want off", got)
		}
		if got := sessionOption(t, first, "default-command"); got != wantShell {
			t.Errorf("session default-command = %q, want %q", got, wantShell)
		}
		if got := sessionOption(t, first, "destroy-unattached"); got != "off" {
			t.Errorf("first session destroy-unattached = %q, want off", got)
		}

		second, _ := tmuxConfEngine(t, hubDir, "second", conf)
		if _, err := second.Up(); err != nil {
			t.Fatalf("second Up(): %v", err)
		}
		if got := sessionOption(t, second, "destroy-unattached"); got != "off" {
			t.Errorf("second session destroy-unattached = %q, want off", got)
		}
	})

	t.Run("FileEndingTheSessionFailsTheBootAndLeavesNoServer", func(t *testing.T) {
		tests := []struct {
			name  string
			lines func(session string) []string
		}{
			{"UntargetedDestroyUnattached", func(string) []string { return []string{"set destroy-unattached on"} }},
			{"KillSessionBesideAFileCreatedSession", func(session string) []string {
				return []string{"new-session -d -s operator", "kill-session -t " + exactSessionTarget(session)}
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				conf := writeTmuxConf(t)
				e, _ := tmuxConfEngine(t, t.TempDir(), "worktree", conf)
				if err := os.WriteFile(conf, []byte(strings.Join(tt.lines(e.SessionName()), "\n")+"\n"), 0o644); err != nil {
					t.Fatalf("write operator tmux config: %v", err)
				}
				_, err := e.Up()
				_, listErr := ListSessions(e.cfg.Tmux, e.Socket())
				// Registered only after the check: the kit pre-starts a server of its own on registration.
				tmuxkit.KillOnCleanup(t, e.cfg.Tmux, e.Socket())
				if err == nil {
					t.Fatal("Up() = nil, want an error: the file ends the session")
				}
				for _, want := range []string{"tmux_conf", tmuxConfEnv, conf} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Up() error = %q, want it to name %q", err, want)
					}
				}
				if !IsNoServer(listErr) {
					t.Errorf("ListSessions after the refused boot error = %v, want no server running", listErr)
				}
			})
		}
	})

	t.Run("AppendingFileIsSourcedOncePerServerStart", func(t *testing.T) {
		conf := writeTmuxConf(t, "set -ag @operator_list x")

		t.Run("SecondWorktreeBootedLater", func(t *testing.T) {
			hubDir := t.TempDir()
			first, _ := tmuxConfEngine(t, hubDir, "first", conf)
			if err := bootOwnServer(t, first); err != nil {
				t.Fatalf("Up(): %v", err)
			}
			second, _ := tmuxConfEngine(t, hubDir, "second", conf)
			if _, err := second.Up(); err != nil {
				t.Fatalf("second Up(): %v", err)
			}
			if got := optionValue(t, first, "-gqv", "@operator_list"); got != "x" {
				t.Errorf("@operator_list = %q, want one append", got)
			}
		})

		t.Run("TwoWorktreesBootedConcurrently", func(t *testing.T) {
			hubDir := t.TempDir()
			first, _ := tmuxConfEngine(t, hubDir, "first", conf)
			second, _ := tmuxConfEngine(t, hubDir, "second", conf)
			for i, err := range bootConcurrently(t, first, second) {
				if err != nil {
					t.Fatalf("concurrent Up() #%d: %v", i, err)
				}
			}
			if got := optionValue(t, first, "-gqv", "@operator_list"); got != "x" {
				t.Errorf("@operator_list = %q, want one append", got)
			}
		})
	})

	t.Run("ConcurrentBootsWithTheTwoGlobalKillersKeepBothSessions", func(t *testing.T) {
		conf := writeTmuxConf(t, "set -g destroy-unattached on", "set -g exit-unattached on")
		hubDir := t.TempDir()
		first, _ := tmuxConfEngine(t, hubDir, "first", conf)
		second, _ := tmuxConfEngine(t, hubDir, "second", conf)
		for i, err := range bootConcurrently(t, first, second) {
			if err != nil {
				t.Fatalf("concurrent Up() #%d: %v", i, err)
			}
		}
		for _, e := range []*Engine{first, second} {
			if got := sessionOption(t, e, "destroy-unattached"); got != "off" {
				t.Errorf("session %s destroy-unattached = %q, want off", e.SessionName(), got)
			}
		}
	})

	t.Run("ParseErrorBootsAppliesNothingAndWarns", func(t *testing.T) {
		conf := writeTmuxConf(t, "set -g @before yes", "this-is-not-a-command", "set -g @after yes")
		e, warnings := tmuxConfEngine(t, t.TempDir(), "worktree", conf)
		if err := bootOwnServer(t, e); err != nil {
			t.Fatalf("Up(): %v", err)
		}
		for _, option := range []string{"@before", "@after"} {
			if got := optionValue(t, e, "-gqv", option); got != "" {
				t.Errorf("%s = %q, want unset: a parse error applies nothing", option, got)
			}
		}
		if !strings.Contains(warnings.String(), conf) {
			t.Errorf("warnOut = %q, want it to carry %q", warnings.String(), conf)
		}
	})

	t.Run("RunTimeErrorBetweenValidLinesAppliesBothAndWarns", func(t *testing.T) {
		conf := writeTmuxConf(t, "set -g @before yes", "set -g no-such-option x", "set -g @after yes")
		e, warnings := tmuxConfEngine(t, t.TempDir(), "worktree", conf)
		if err := bootOwnServer(t, e); err != nil {
			t.Fatalf("Up(): %v", err)
		}
		for _, option := range []string{"@before", "@after"} {
			if got := optionValue(t, e, "-gqv", option); got != "yes" {
				t.Errorf("%s = %q, want yes", option, got)
			}
		}
		if !strings.Contains(warnings.String(), conf) {
			t.Errorf("warnOut = %q, want it to carry %q", warnings.String(), conf)
		}
	})

	t.Run("FileCreatedSessionIsHiddenAndNeverKeepsTheServerAlive", func(t *testing.T) {
		conf := writeTmuxConf(t, "new-session -d -s operator")
		e, _ := tmuxConfEngine(t, t.TempDir(), "worktree", conf)
		if err := bootOwnServer(t, e); err != nil {
			t.Fatalf("Up(): %v", err)
		}
		listed, err := ListSessions(e.cfg.Tmux, e.Socket())
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		if len(listed) != 1 || listed[0] != e.SessionName() {
			t.Errorf("ListSessions = %v, want only %q", listed, e.SessionName())
		}
		// The session loop needs a client to expand against: tmux's server exits on `#{S:}` without one.
		startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(120, 30)...), 120, 30)
		waitForClientAttached(t, e, 15*time.Second)
		client := strings.TrimSpace(mustTmuxOutput(t, e, "list-clients", "-F", "#{client_name}"))
		bar := mustTmuxOutput(t, e, "display-message", "-c", client, "-p", "#{T:status-format[1]}")
		if !strings.Contains(bar, e.SessionName()) || strings.Contains(bar, "operator") {
			t.Errorf("status-format[1] = %q, want a button for %q and none for the file-created session", bar, e.SessionName())
		}

		if _, err := e.Down(); err != nil {
			t.Fatalf("Down(): %v", err)
		}
		if _, err := ListSessions(e.cfg.Tmux, e.Socket()); !IsNoServer(err) {
			t.Errorf("ListSessions after Down error = %v, want no server running", err)
		}
	})

	t.Run("RunTimeErrorBesideTheGlobalKillersBootsWarnsAndReadsBothPinsOff", func(t *testing.T) {
		conf := writeTmuxConf(t, "set -g destroy-unattached on", "set -g no-such-option x", "set -g exit-unattached on")
		e, warnings := tmuxConfEngine(t, t.TempDir(), "worktree", conf)
		if err := bootOwnServer(t, e); err != nil {
			t.Fatalf("Up(): %v", err)
		}
		if got := optionValue(t, e, "-gqv", "destroy-unattached"); got != "off" {
			t.Errorf("global destroy-unattached = %q, want off", got)
		}
		if got := optionValue(t, e, "-sqv", "exit-unattached"); got != "off" {
			t.Errorf("exit-unattached = %q, want off", got)
		}
		if !strings.Contains(warnings.String(), conf) {
			t.Errorf("warnOut = %q, want it to carry %q", warnings.String(), conf)
		}
	})
}
