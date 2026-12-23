// premerge_test.go covers the pre-merge step that Finalize runs ahead of its merge-in.
// It drives Finalize's Call with the package's fake resolver and recording seam closures.

package landingshed

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPreMerge_ClearsOwnParkedMergeIn pins that Finalize aborts only the merge-in it parked itself.
// Any other merge in the task worktree may hold someone's work, so it is left as it stands.
func TestPreMerge_ClearsOwnParkedMergeIn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const resolverRan = "the resolver ran"
	own := fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Verb: "merge-in", Source: "main"}
	for _, tt := range []struct {
		name       string
		state      fabriclayout.MidMergeState
		stopErr    error
		wantCalls  string
		wantReason string
	}{
		{
			name: "the row's own parked merge-in is aborted and merged afresh", state: own,
			wantCalls: "stop,abort", wantReason: resolverRan,
		},
		{
			name: "a conflict session that cannot be stopped leaves the merge untouched", state: own, stopErr: errors.New("stop boom"),
			wantCalls: "stop", wantReason: "a conflict session of this run (strand guid-1) is still live",
		},
		{
			name:       "a parked merge verb stays",
			state:      fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Verb: "merge", Source: "main"},
			wantReason: "a fabric merge (merge of main) is in progress",
		},
		{
			name:       "a parked merge-in of another source stays",
			state:      fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Verb: "merge-in", Source: "other"},
			wantReason: "a fabric merge (merge-in of other) is in progress",
		},
		{
			name:       "a merge started with git stays",
			state:      fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeForeign, Conflicts: []string{"a.txt"}},
			wantReason: "that fabric did not start is in progress",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls []string
			res := &recordingResolver{result: mergeresolve.Result{Outcome: mergeresolve.OutcomeStuck, Reason: resolverRan}}
			fz := &Finalize{
				deps:         newTestDeps(t),
				resolver:     res,
				parentOpener: func() (parentMerger, error) { return &recordingParentMerger{}, nil },
				premerge: preMerge{
					mergeState: func() (fabriclayout.MidMergeState, error) { return tt.state, nil },
					abortMerge: func() error { calls = append(calls, "abort"); return nil },
					stopConflictSession: func() (string, error) {
						calls = append(calls, "stop")
						return "guid-1", tt.stopErr
					},
				},
			}

			reason := requireFinalizeReason(t, shedfake.RequireOutcome(t, fz, shedengine.Stuck))

			if !strings.Contains(reason, tt.wantReason) {
				t.Errorf("reason = %q; want it to carry %q", reason, tt.wantReason)
			}
			if got := strings.Join(calls, ","); got != tt.wantCalls {
				t.Errorf("seam calls = %q; want %q", got, tt.wantCalls)
			}
			if want := tt.wantReason == resolverRan; res.called != want {
				t.Errorf("merge-in ran = %v; want %v", res.called, want)
			}
		})
	}
}
