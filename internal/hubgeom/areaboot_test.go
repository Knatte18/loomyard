// areaboot_test.go tests how a process tells it belongs to a session narrowed to one pair, and the refusal that follows.

package hubgeom

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestNarrowedSession pins which processes count as a narrowed session, the pair slug each answers,
// and that the hub-daemon refusal holds exactly for them, naming its way forward.
// It sets the session's variables through t.Setenv, which is process-global state, so it does not run in parallel.
func TestNarrowedSession(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name         string
		narrowedEnv  string
		strand       string
		wantSlug     string
		wantNarrowed bool
	}{
		{name: "NoMark", strand: "ly:pair-slug:darn"},
		{name: "ATaskSession", narrowedEnv: "1", strand: "ly:pair-slug:darn", wantSlug: "pair-slug", wantNarrowed: true},
		{name: "AStrandNameThatDoesNotParse", narrowedEnv: "1", strand: "no-name", wantNarrowed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(areaengine.SessionNarrowedEnv, tt.narrowedEnv)
			t.Setenv(agentname.StrandNameEnv, tt.strand)

			slug, narrowed := NarrowedSession()
			if slug != tt.wantSlug || narrowed != tt.wantNarrowed {
				t.Errorf("NarrowedSession() = %q, %v; want %q, %v", slug, narrowed, tt.wantSlug, tt.wantNarrowed)
			}
			err := RefuseHubDaemonFromNarrowedSession("farm listener")
			if (err != nil) != tt.wantNarrowed {
				t.Fatalf("RefuseHubDaemonFromNarrowedSession() = %v; want a refusal %v", err, tt.wantNarrowed)
			}
			if err != nil && (!strings.Contains(err.Error(), "farm listener") || !strings.Contains(err.Error(), "way forward:")) {
				t.Errorf("RefuseHubDaemonFromNarrowedSession() = %v; want the daemon and a way forward named", err)
			}
			// The narrowed check runs before any area read, so a narrowed session needs no hub fixture.
			if tt.wantNarrowed {
				spawnErr := RefuseSpawnOutsideArea(t.TempDir())
				if spawnErr == nil || !strings.Contains(spawnErr.Error(), "way forward:") {
					t.Errorf("RefuseSpawnOutsideArea() = %v; want a refusal naming a way forward", spawnErr)
				}
			}
		})
	}
}
