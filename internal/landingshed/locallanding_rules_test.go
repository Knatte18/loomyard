// locallanding_rules_test.go covers how a landing that merges on GitHub waits for the push its parent branch owes.
// It runs over the gate fixture with scripted reads of the parent's push state.

package landingshed

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFinalize_AGitHubLandingWaitsForTheParentsPushBeforeTheLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		state ParentPush
		// wantTransient is whether the call ends in a git-transport transient error.
		wantTransient bool
		// wantInReason names what the halting reason of a refused push must carry.
		wantInReason []string
	}{
		{name: "AnOwedPushEndsInATransientStopTheReStepGoesOnFrom", state: ParentPush{Owed: true}, wantTransient: true},
		{
			name:         "ARefusedPushHaltsNamingItsWayForwardAndTheResume",
			state:        ParentPush{Owed: true, Refused: true, WayForward: "run the recorded step"},
			wantInReason: []string{LandingStopPrefix, "run the recorded step", "run `lym loom resume` in the task worktree"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFinalizeGateFixture(t)
			fx.fz.resolver = &tipRecordingResolver{}
			fx.fz.deps.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) {
				return fabriclayout.ParentTips{Local: "p1", Upstream: "u0", Relation: fabriclayout.ParentAhead}, nil
			}
			fx.fz.deps.ParentAheadByOwed = func() (bool, error) { return true, nil }
			fx.fz.deps.PullRequest = PullRequestDeps{
				RecordPath:     filepath.Join(fx.deps.ScratchDir, "pull-request.json"),
				RecordLockPath: filepath.Join(fx.deps.ScratchDir, "pull-request.lock"),
				Mode:           func() (string, error) { return beamsetting.PullRequestTrail, nil },
			}
			fx.fz.deps.ParentPushState = func() (ParentPush, error) { return tt.state, nil }
			fx.fz.guard = newParentGuard(fx.fz.deps)

			outcome, ptr, err := fx.fz.Call(context.Background())

			if tt.wantTransient {
				if outcome != "" || shedengine.TransientOf(err) != shedengine.TransientGitTransport {
					t.Errorf("Call() = %q, %v; want a git-transport transient stop", outcome, err)
				}
			} else {
				if err != nil || outcome != shedengine.Stuck || !ptr.Halt || ptr.HaltKind != string(HaltParentPushRefused) {
					t.Fatalf("Call() = %q, %+v, %v; want a halting Stuck of kind %q", outcome, ptr, err, HaltParentPushRefused)
				}
				for _, want := range tt.wantInReason {
					if !strings.Contains(ptr.Reason, want) {
						t.Errorf("reason = %q; want it to hold %q", ptr.Reason, want)
					}
				}
			}
			if len(fx.merger.calls) != 0 {
				t.Errorf("parent-side merges = %d; want none before the push is done", len(fx.merger.calls))
			}
			if _, held, err := fx.fz.deps.Lock.Store.Read("main"); err != nil || held {
				t.Errorf("parent lock held = %v, %v; want it never taken", held, err)
			}
		})
	}
}
