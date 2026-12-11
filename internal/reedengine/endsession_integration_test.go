// endsession_integration_test.go proves endSessionByNameVia against a real tmux:
// which kills it issues, and that it ends the server only after the last session.
// One flow on one server serves every step, because the last session's end kills the server.

package reedengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestEndSessionByName pins which kills endSessionByNameVia issues.
// The steps run in order on one server holding two sessions, so the subtests do not run in parallel.
// An absent session gets no kill.
// An exact-match kill-session runs alone while sibling sessions remain.
// Kill-server runs after the last session, and the server's socket file is gone then.
// A server that is no longer running reads as an absent session.
func TestEndSessionByName(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	startSessionNamed(t, e, "pair")
	startSessionNamed(t, e, "other")
	calls := recordTmuxCalls(t, e)
	// end ends the named session and returns whether it did, with the kills that call issued.
	end := func(t *testing.T, name string) (ended bool, killSessions, killServers int) {
		t.Helper()
		sessionsBefore, serversBefore := calls.Count("kill-session"), calls.Count("kill-server")
		ended, err := endSessionByNameVia(e.tmux, e.socketProcesses, "", e.Socket(), name, e.geom.LogsDir)
		if err != nil {
			t.Fatalf("endSessionByNameVia(%q) error: %v", name, err)
		}
		return ended, calls.Count("kill-session") - sessionsBefore, calls.Count("kill-server") - serversBefore
	}
	assertEnd := func(t *testing.T, name string, wantEnded bool, wantKillSessions, wantKillServers int) {
		t.Helper()
		ended, killSessions, killServers := end(t, name)
		if ended != wantEnded {
			t.Fatalf("endSessionByNameVia(%q) = %v, want %v", name, ended, wantEnded)
		}
		if killSessions != wantKillSessions {
			t.Errorf("kill-session calls = %d, want %d: %v", killSessions, wantKillSessions, calls.Sequence())
		}
		if killServers != wantKillServers {
			t.Errorf("kill-server calls = %d, want %d: %v", killServers, wantKillServers, calls.Sequence())
		}
		if wantKillSessions > 0 {
			if argv := calls.LastArgv("kill-session"); !slices.Equal(argv, []string{"kill-session", "-t", "=" + name}) {
				t.Errorf("kill-session argv = %v, want exact-match target =%s", argv, name)
			}
		}
	}
	remainingSessions := func(t *testing.T) []string {
		t.Helper()
		got := strings.Fields(mustTmuxOutput(t, e, "list-sessions", "-F", "#{session_name}"))
		slices.Sort(got)
		return got
	}

	t.Run("AbsentSessionGetsNoKill", func(t *testing.T) {
		assertEnd(t, "ghost", false, 0, 0)
		if got, want := remainingSessions(t), []string{"other", "pair"}; !slices.Equal(got, want) {
			t.Errorf("sessions after the end = %v, want %v", got, want)
		}
	})

	t.Run("SiblingsRemainKeepsServer", func(t *testing.T) {
		assertEnd(t, "pair", true, 1, 0)
		if got, want := remainingSessions(t), []string{"other"}; !slices.Equal(got, want) {
			t.Errorf("sessions after the end = %v, want %v", got, want)
		}
	})

	t.Run("LastSessionKillsServer", func(t *testing.T) {
		assertEnd(t, "other", true, 1, 1)
		if _, err := os.Lstat(filepath.Join(socketDirFromEnv(), e.Socket())); !os.IsNotExist(err) {
			t.Errorf("socket file of %s after the last session ended: err = %v; want it removed", e.Socket(), err)
		}
	})

	t.Run("AServerThatIsNotRunningReadsAsAnAbsentSession", func(t *testing.T) {
		assertEnd(t, "other", false, 0, 0)
	})
}
