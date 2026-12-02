// endsession_integration_test.go proves endSessionByNameVia against a real tmux:
// which kills it issues, and that it ends the server only after the last session.
// Each case owns its server, because the last session's end kills it.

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
// An absent session gets no kill.
// An exact-match kill-session runs alone while sibling sessions remain.
// Kill-server runs after the last session, and the server's socket file is gone then.
func TestEndSessionByName(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tests := []struct {
		name            string
		sessions        []string
		wantEnded       bool
		wantKillSession int
		wantKillServer  int
		wantRemaining   []string
	}{
		{name: "AbsentSessionTouchesNothing"},
		{name: "SiblingsRemainKeepsServer", sessions: []string{"pair", "other"}, wantEnded: true, wantKillSession: 1, wantRemaining: []string{"other"}},
		{name: "LastSessionKillsServer", sessions: []string{"pair"}, wantEnded: true, wantKillSession: 1, wantKillServer: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newIntegrationEngine(t, "off")
			for _, name := range tt.sessions {
				startSessionNamed(t, e, name)
			}
			calls := recordTmuxCalls(t, e)

			ended, err := endSessionByNameVia(e.tmux, "", e.Socket(), "pair")

			if err != nil {
				t.Fatalf("endSessionByNameVia() error: %v", err)
			}
			if ended != tt.wantEnded {
				t.Fatalf("endSessionByNameVia() = %v, want %v", ended, tt.wantEnded)
			}
			if got := calls.Count("kill-session"); got != tt.wantKillSession {
				t.Errorf("kill-session calls = %d, want %d: %v", got, tt.wantKillSession, calls.Sequence())
			}
			if got := calls.Count("kill-server"); got != tt.wantKillServer {
				t.Errorf("kill-server calls = %d, want %d: %v", got, tt.wantKillServer, calls.Sequence())
			}
			if tt.wantKillSession > 0 {
				if argv := calls.LastArgv("kill-session"); !slices.Equal(argv, []string{"kill-session", "-t", "=pair"}) {
					t.Errorf("kill-session argv = %v, want exact-match target =pair", argv)
				}
			}
			if tt.wantKillServer > 0 {
				if _, err := os.Lstat(filepath.Join(socketDirFromEnv(), e.Socket())); !os.IsNotExist(err) {
					t.Errorf("socket file of %s after the last session ended: err = %v; want it removed", e.Socket(), err)
				}
				return
			}
			if tt.wantRemaining != nil {
				out := mustTmuxOutput(t, e, "list-sessions", "-F", "#{session_name}")
				if got := strings.Fields(out); !slices.Equal(got, tt.wantRemaining) {
					t.Errorf("sessions after the end = %v, want %v", got, tt.wantRemaining)
				}
			}
		})
	}
}
