// hubdaemontent_test.go tests the refusal of a hub daemon started from a process inside a tent.

package hubgeom

import (
	"strings"
	"testing"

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
			t.Setenv(tenting.InsideEnv, tt.tentEnv)

			err := RefuseHubDaemonInTent("farm listener", "take the step the caller names")
			if (err != nil) != tt.wantRefused {
				t.Fatalf("RefuseHubDaemonInTent() = %v; want a refusal %v", err, tt.wantRefused)
			}
			if !tt.wantRefused {
				return
			}
			for _, want := range []string{"farm listener", "inside a tent", "way forward: take the step the caller names"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("RefuseHubDaemonInTent() = %v; want it to name %q", err, want)
				}
			}
		})
	}
}
