// wayforward_test.go covers the per-check mapping of `wayForward` over in-memory preflight reports.
// The rows that need a real hub belong to the integration suite:
// a dirty task worktree, and a `_lym` checkout off its paired branch.

package preflightshed

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	for _, tt := range []struct {
		name    string
		failure preflight.Failure
		want    string
	}{
		{"WorktreeClean", preflight.Failure{Check: preflight.CheckWorktreeClean, Reason: "dirty"}, "lym fabric commit"},
		{"WorktreeCleanOnlyLinks", preflight.Failure{Check: preflight.CheckWorktreeClean, Reason: "lym's own links that git does not ignore: _lym"}, ""},
		{"FabricSync", preflight.Failure{Check: preflight.CheckFabricSync, Reason: "off branch"}, "`lym fabric checkout`"},
		{"FabricSyncDetached", preflight.Failure{Check: preflight.CheckFabricSync, Reason: "detached", Detached: true, Branch: "feat"}, "`lym fabric checkout feat`"},
		{"FabricSyncDetachedFromAnUnknownBranch", preflight.Failure{Check: preflight.CheckFabricSync, Reason: "detached", Detached: true}, "`lym fabric checkout <branch>`"},
		{"FabricReady", preflight.Failure{Check: preflight.CheckFabricReady, Reason: "no _lym worktree"}, "lym fabric reconcile"},
		{"Junction", preflight.Failure{Check: preflight.CheckJunction, Reason: "broken link"}, "lym fabric reconcile"},
		{"JunctionConfigLoad", preflight.Failure{Check: preflight.CheckJunction, Reason: "junction check unavailable: cannot load fabric.yaml: bad"}, ""},
		{"Geometry", preflight.Failure{Check: preflight.CheckGeometry, Reason: "no repo"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var r preflight.Report
			r.Add(tt.failure)
			got := wayForward(r)
			if tt.want == "" {
				if got != "" {
					t.Errorf("wayForward() = %q; want none", got)
				}
				return
			}
			if !strings.HasPrefix(got, "; way forward: ") || !strings.Contains(got, tt.want) || !strings.Contains(got, "re-step") || !strings.HasSuffix(got, "; a session lym refuses the verb from reports status: FAILED and the orch runs it") {
				t.Errorf("wayForward() = %q; want a trailing way forward naming %q", got, tt.want)
			}
		})
	}

	var both preflight.Report
	both.AddFailure(preflight.CheckFabricReady, "a")
	both.AddFailure(preflight.CheckJunction, "b")
	if got := wayForward(both); strings.Count(got, "lym fabric reconcile") != 1 {
		t.Errorf("wayForward(ready+junction) = %q; want reconcile named once", got)
	}
}
