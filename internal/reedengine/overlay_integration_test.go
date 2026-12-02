// overlay_integration_test.go proves the session listing and the reap seam's tmux halves against a real tmux.
// ListSessions tells an empty server, a server with sessions and a missing server apart.
// The reap seam lists the panes of every window of a session and kills the session, listing first.

package reedengine

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestListSessions_RealTmux runs its steps in order on one server of its own.
// It asserts the server's whole session set.
func TestListSessions_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tmuxPath := newSharedServerEngine(t).cfg.Tmux
	key := tmuxkit.Socket(t, tmuxPath)
	cmd := NewTmuxCmd(tmuxPath, key)

	t.Run("AnEmptyServerListsNothingWithoutAnError", func(t *testing.T) {
		got, err := ListSessions(tmuxPath, key)
		if err != nil || len(got) != 0 {
			t.Errorf("ListSessions on a server with no session = (%v, %v), want an empty list and nil", got, err)
		}
	})

	t.Run("EveryReedSessionOfTheServerIsListed", func(t *testing.T) {
		want := []string{"alpha", "beta", "gamma"}
		for _, name := range want {
			if err := cmd.run("new-session", "-d", "-s", name); err != nil {
				t.Fatalf("new-session %s: %v", name, err)
			}
			if err := cmd.run("set-option", "-t", exactSessionWindowTarget(name), reedSessionOption, "1"); err != nil {
				t.Fatalf("mark session %s: %v", name, err)
			}
		}
		got, err := ListSessions(tmuxPath, key)
		if err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("ListSessions = %v, want %v", got, want)
		}
	})

	t.Run("AServerThatStoppedAnsweringIsNoServer", func(t *testing.T) {
		if err := cmd.run("kill-server"); err != nil {
			t.Fatalf("kill-server: %v", err)
		}
		// kill-server returns before the server exits, and a listing that reaches the dying server fails otherwise,
		// so the listing is read until the server is gone.
		waitUntil(t, 10*time.Second, "ListSessions never answered no server after kill-server", func() bool {
			_, err := ListSessions(tmuxPath, key)
			return err != nil && IsNoServer(err)
		})
	})

	t.Run("AKeyNothingEverListenedOnIsNoServer", func(t *testing.T) {
		absent := key + "-never-started-" + strconv.Itoa(os.Getpid())
		if _, err := ListSessions(tmuxPath, absent); err == nil || !IsNoServer(err) {
			t.Errorf("ListSessions on an absent socket error = %v, want one IsNoServer admits", err)
		}
	})
}

// livePanesOfSession reads the panes of every window of e's session from tmux's own fields.
func livePanesOfSession(t *testing.T, e *Engine) []LivePane {
	t.Helper()
	out := mustTmuxOutput(t, e, "list-panes", "-s", "-t", exactSessionTarget(e.SessionName()),
		"-F", "#{pane_id} #{pane_dead} #{pane_top} #{pane_width} #{pane_height} #{pane_pid}")
	var panes []LivePane
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 6 {
			t.Fatalf("list-panes line %q, want six fields", line)
		}
		numbers := make([]int, 4)
		for i, field := range fields[2:] {
			n, err := strconv.Atoi(field)
			if err != nil {
				t.Fatalf("list-panes field %q: %v", field, err)
			}
			numbers[i] = n
		}
		panes = append(panes, LivePane{ID: fields[0], Dead: fields[1] == "1", Top: numbers[0], Width: numbers[1], Height: numbers[2], PID: numbers[3]})
	}
	return panes
}

func TestReapSessionPanes_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	t.Run("EveryPaneOfEveryWindowIsListedWithTmuxsOwnFields", func(t *testing.T) {
		t.Parallel()
		e := newSharedServerEngine(t)
		openRawWindow(t, e, "")
		want := livePanesOfSession(t, e)
		calls := recordTmuxCalls(t, e)

		got, err := reapSessionPanes(e.tmux, e.SessionName())

		if err != nil {
			t.Fatalf("reapSessionPanes() unexpected error: %v", err)
		}
		if len(got) != len(want) || len(want) < 2 {
			t.Fatalf("reapSessionPanes() = %+v, want the %d panes of two windows: %+v", got, len(want), want)
		}
		for i := range want {
			if got[i].ID != want[i].ID || got[i].Dead != want[i].Dead || got[i].Top != want[i].Top ||
				got[i].Width != want[i].Width || got[i].Height != want[i].Height || got[i].PID != want[i].PID {
				t.Errorf("reapSessionPanes()[%d] = %+v, want the fields of %+v", i, got[i], want[i])
			}
		}
		listings := calls.ArgvFor(sessionListVerb)
		if len(listings) != 1 || !slices.Equal(listings[0][:4], []string{"list-panes", "-s", "-t", exactSessionTarget(e.SessionName())}) {
			t.Errorf("reapSessionPanes() listed with %v, want one session-wide list-panes -s -t %s", listings, exactSessionTarget(e.SessionName()))
		}
	})
}

// TestReapSession_CallOrdering_RealTmux pins that the pane listing runs before kill-session.
// The listing feeds the reap roots, and a listing failure does not keep the kill from being issued.
// For a session tmux does not know, the issued kill-session itself reports the missing session.
func TestReapSession_CallOrdering_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tests := []struct {
		name          string
		sessionExists bool
	}{
		{name: "list-panes then kill-session", sessionExists: true},
		{name: "list-panes failure still reaches kill-session", sessionExists: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			session := e.SessionName()
			if !tt.sessionExists {
				session += "-absent"
			}
			wantPIDs := []int{}
			if tt.sessionExists {
				for _, pane := range livePanesOfSession(t, e) {
					wantPIDs = append(wantPIDs, pane.PID)
				}
			}
			calls := recordTmuxCalls(t, e)

			live, panesErr := reapSessionPanes(e.tmux, session)
			if tt.sessionExists != (panesErr == nil) {
				t.Fatalf("reapSessionPanes() error = %v, want an error exactly when the session is absent", panesErr)
			}
			roots := sessionReapRoots(live)
			if !slices.Equal(roots, wantPIDs) && !(len(roots) == 0 && len(wantPIDs) == 0) {
				t.Errorf("sessionReapRoots(live) = %v, want the pids tmux reports for the session's panes: %v", roots, wantPIDs)
			}
			killErr := reapSessionKill(e.tmux, session)

			if want := []string{sessionListVerb, "kill-session"}; !slices.Equal(calls.Sequence(), want) {
				t.Errorf("call sequence = %v, want %v", calls.Sequence(), want)
			}
			if tt.sessionExists != (killErr == nil) {
				t.Errorf("reapSessionKill() error = %v, want an error exactly when the session is absent", killErr)
			}
			if up, err := e.tmux.hasSession(session); err != nil || up {
				t.Errorf("hasSession(%s) after the kill = (%v, %v), want (false, nil)", session, up, err)
			}
		})
	}
}
