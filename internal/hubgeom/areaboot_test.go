// areaboot_test.go tests how a process tells it belongs to a session narrowed to one pair or runs inside a tent,
// and the refusal of a hub daemon that follows.

package hubgeom

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRefuseHubDaemonInTent pins that a process inside a tent refuses every hub daemon start, naming its way forward,
// and that a process outside one refuses none.
// It sets the session's variables through t.Setenv, which is process-global state, so it does not run in parallel.
func TestRefuseHubDaemonInTent(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name        string
		tentEnv     string
		wantRefused bool
	}{
		{name: "OutsideATent"},
		{name: "InsideATent", tentEnv: "1", wantRefused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(SessionNarrowedEnv, "")
			t.Setenv(tenting.InsideEnv, tt.tentEnv)

			err := RefuseHubDaemonFromSession("farm listener", "take the step the caller names")
			if (err != nil) != tt.wantRefused {
				t.Fatalf("RefuseHubDaemonFromSession() = %v; want a refusal %v", err, tt.wantRefused)
			}
			if !tt.wantRefused {
				return
			}
			for _, want := range []string{"farm listener", "inside a tent", "way forward: take the step the caller names"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("RefuseHubDaemonFromSession() = %v; want it to name %q", err, want)
				}
			}
			// The tent check runs before any area read, so a process inside a tent needs no hub fixture.
			spawnErr := RefuseSpawnOutsideArea(t.TempDir())
			if spawnErr == nil || !strings.Contains(spawnErr.Error(), "inside a tent") || !strings.Contains(spawnErr.Error(), "way forward: run `lym beam start`") {
				t.Errorf("RefuseSpawnOutsideArea() = %v; want the refusal inside a tent naming `lym beam start`", spawnErr)
			}
		})
	}
}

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
			t.Setenv(SessionNarrowedEnv, tt.narrowedEnv)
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
