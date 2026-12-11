// tmuxconf_test.go — tests for the operator tmux config feature's path validation.

package reedengine

import (
	"bytes"
	"errors"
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

// TestTmuxConfBootGuard pins the boot guard's chained argv and its candidacy from the server identity.
// It also pins the guard's refusals, a pin that does not read back off and a boot session the file ended,
// and the warning a failed guard run raises.
// The guard's effect on a real server is pinned in tmuxconf_integration_test.go.
// It swaps the process-global logger output, so it does not run parallel.
func TestTmuxConfBootGuard(t *testing.T) {
	tiergate.Require(t, 0)
	const path = "/home/operator/tmux.conf"
	claimWithPath := "set-option -s @lym_tmux_conf_claimed sourced ; source-file " + path
	claimWithoutPath := "set-option -s @lym_tmux_conf_claimed empty"
	pins := []string{"set-option", "-g", "destroy-unattached", "off", ";", "set-option", "-s", "exit-unattached", "off"}
	withPins := func(head ...string) []string { return append(append([]string{}, head...), pins...) }

	guardEngine := func(t *testing.T) (*Engine, *fakeTmux, *bytes.Buffer) {
		t.Helper()
		var logBuf, warnBuf bytes.Buffer
		logger.SetOutput(&logBuf)
		t.Cleanup(func() { logger.SetOutput(logger.DefaultOutput()) })
		e := newTestEngine(t)
		e.warnOut = &warnBuf
		fake := installFakeTmux(t, e)
		fake.answer("show-options", "off\noff\n", nil)
		return e, fake, &warnBuf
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
			e, fake, _ := guardEngine(t)
			identities(fake, "200 2")
			fake.answer("show-options", readBack, nil)
			if err := e.guardBootSessionLocked("100 1", path); err == nil {
				t.Errorf("guardBootSessionLocked() with read-back %q = nil, want an error", readBack)
			}
		}
	})

	t.Run("CandidacyFollowsTheServerIdentity", func(t *testing.T) {
		tests := []struct {
			name          string
			before        string
			wantCandidate bool
		}{
			{"IdentityChanged", "100 1", true},
			{"NoServerSeenBefore", "", true},
			{"JoinedTheSeenServer", "200 2", false},
		}
		for _, tt := range tests {
			e, fake, _ := guardEngine(t)
			identities(fake, "200 2")

			if err := e.guardBootSessionLocked(tt.before, path); err != nil {
				t.Errorf("%s: guardBootSessionLocked() = %v, want nil", tt.name, err)
				continue
			}

			firstVerb, otherVerb := "set-option", "if-shell"
			if tt.wantCandidate {
				firstVerb, otherVerb = "if-shell", "set-option"
			}
			calls := fake.ArgvFor(firstVerb)
			if len(calls) != 1 || fake.Count(otherVerb) != 0 {
				t.Errorf("%s: %s calls = %q and %s calls = %d, want one guard call opening with %s",
					tt.name, firstVerb, calls, otherVerb, fake.Count(otherVerb), firstVerb)
				continue
			}
			if hasClaim := slices.Contains(calls[0], claimWithPath); hasClaim != tt.wantCandidate {
				t.Errorf("%s: guard call %q carries the claim = %v, want %v", tt.name, calls[0], hasClaim, tt.wantCandidate)
			}
		}
	})

	t.Run("GoneBootSessionRefusesAndEndsTheServerOnlyWhenNoReedSessionRemains", func(t *testing.T) {
		lostServer := errors.New("lost server")
		tests := []struct {
			name            string
			listing         string
			listingErr      error
			socketPIDs      []int
			socketScanErr   error
			wantServerEnded bool
		}{
			{name: "AnotherSessionRemains", listing: "other\n"},
			{name: "NoSessionRemains", wantServerEnded: true},
			{name: "ListingFailsWithTheSocketFree", listingErr: lostServer, wantServerEnded: true},
			{name: "ListingFailsWithAProcessOnTheSocket", listingErr: lostServer, socketPIDs: []int{5151}},
			{name: "ListingAndSocketScanFail", listingErr: lostServer, socketScanErr: errors.New("list /proc: permission denied")},
		}
		for _, tt := range tests {
			e, fake, _ := guardEngine(t)
			identities(fake, "200 2")
			fake.answer("has-session", "", exitCodeErr{code: 1})
			fake.answer("list-sessions", tt.listing, tt.listingErr)
			e.serverProcesses = func() ([]int, error) { return tt.socketPIDs, tt.socketScanErr }

			err := e.guardBootSessionLocked("100 1", path)

			if err == nil {
				t.Errorf("%s: guardBootSessionLocked() = nil, want an error for the vanished session", tt.name)
				continue
			}
			for _, want := range []string{"tmux_conf", tmuxConfEnv, path} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%s: error = %q, want it to name %q", tt.name, err, want)
				}
			}
			if got := fake.Count("kill-server"); (got == 1) != tt.wantServerEnded || got > 1 {
				t.Errorf("%s: kill-server calls = %d, want the server ended = %v", tt.name, got, tt.wantServerEnded)
			}
		}
	})

	t.Run("FailedGuardRunWarnsOnlyWhenACandidateSourcesAFile", func(t *testing.T) {
		tests := []struct {
			name       string
			before     string
			path       string
			failedVerb string
			wantWarn   bool
		}{
			{"CandidateWithPath", "100 1", path, "if-shell", true},
			{"CandidateWithoutPath", "100 1", "", "if-shell", false},
			{"NonCandidate", "200 2", path, "set-option", false},
		}
		for _, tt := range tests {
			e, fake, warnings := guardEngine(t)
			identities(fake, "200 2")
			fake.answer(tt.failedVerb, "", errors.New("source failed"))

			if err := e.guardBootSessionLocked(tt.before, tt.path); err != nil {
				t.Errorf("%s: guardBootSessionLocked() = %v, want nil: a failed guard run only warns", tt.name, err)
				continue
			}

			if got := warnings.Len() > 0; got != tt.wantWarn {
				t.Errorf("%s: warnOut = %q, want a warning = %v", tt.name, warnings.String(), tt.wantWarn)
			}
			if tt.wantWarn && !strings.Contains(warnings.String(), tt.path) {
				t.Errorf("%s: warnOut = %q, want it to carry %q", tt.name, warnings.String(), tt.path)
			}
		}
	})
}

// TestServerIdentityLocked pins that the identity is what the server prints for its pid and start time, trimmed.
// It is empty when the round trip fails or prints nothing, as for a socket with no server.
func TestServerIdentityLocked(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		out  string
		err  error
		want string
	}{
		{"TrimmedPidAndStartTime", "4321 1787043918\n", nil, "4321 1787043918"},
		{"EmptyWhenNoServerAnswers", "", errors.New("no server running"), ""},
		{"EmptyWhenTheAnswerIsEmpty", "\n", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answer("display-message", tt.out, tt.err)

			if got := e.serverIdentityLocked(); got != tt.want {
				t.Errorf("serverIdentityLocked() = %q, want %q", got, tt.want)
			}
			if got := fake.LastArgv("display-message"); len(got) == 0 || got[len(got)-1] != "#{pid} #{start_time}" {
				t.Errorf("display-message argv = %q, want it to end with the pid and start time format", got)
			}
		})
	}
}
