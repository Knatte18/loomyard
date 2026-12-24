// finalize_preverify_test.go drives Finalize's pre-verify while another run holds the parent lock.
// It runs over the gate fixture and a real parentlock.Store.

package landingshed

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// upToDateResolver answers a merge of the parent as up to date when it brings the parent commit the last merge brought.
type upToDateResolver struct {
	// local is the local parent branch's head, which a merge of "" brings in.
	local *string
	last  string
}

// Resolve returns a resolved merge of tip, or of the local parent head when tip is empty.
// The merge is up to date when the last call merged the same commit.
func (r *upToDateResolver) Resolve(_ context.Context, _, tip string) (mergeresolve.Result, error) {
	merged := tip
	if merged == "" {
		merged = *r.local
	}
	upToDate := merged == r.last
	r.last = merged
	return resolved(upToDate), nil
}

func TestFinalize_PreVerifiesWhileAnotherRunHoldsTheLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failing := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}
	passing := verifytree.Result{Status: verifytree.StatusPassed}
	tests := []struct {
		name string
		// whileWaiting, when set, moves the parent or the task head while the run waits for the lock.
		whileWaiting func(parent, head *string)
		// refused makes the gate's log hold only the error envelope of a call the farm refused.
		refused bool
		// landedDuringGate makes a lock holder's batch land the run during the first verify.
		landedDuringGate bool
		// gates scripts the verifies in order;
		// the last answers every later one.
		gates []verifytree.Result
		// wantLockAtVerify is whether the run held the parent lock at each verify.
		wantLockAtVerify []bool
	}{
		{name: "an unmoved parent lands on the pre-verify's pass", gates: []verifytree.Result{passing}, wantLockAtVerify: []bool{false}},
		{
			name:         "a parent that moved during the wait is gated under the lock",
			whileWaiting: func(parent, _ *string) { *parent = "p2" }, gates: []verifytree.Result{passing}, wantLockAtVerify: []bool{false, true},
		},
		{
			name:         "a task head moved during the wait is gated under the lock",
			whileWaiting: func(_, head *string) { *head = "t9" }, gates: []verifytree.Result{passing}, wantLockAtVerify: []bool{false, true},
		},
		{name: "a gate that shows no failed run is no pass", refused: true, gates: []verifytree.Result{failing, passing}, wantLockAtVerify: []bool{false, true}},
		{name: "a failure of a run landed during the gate runs no fixer", landedDuringGate: true, gates: []verifytree.Result{failing}, wantLockAtVerify: []bool{false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFinalizeGateFixture(t)
			parent := "p1"
			fx.fz.deps.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) {
				return fabriclayout.ParentTips{Local: parent, Upstream: parent, Relation: fabriclayout.ParentEqual}, nil
			}
			fx.merger.preMergeHeadSHA = &parent
			fx.fz.resolver = &upToDateResolver{local: &parent}
			store := fx.deps.Lock.Store
			other := parentlock.Owner{Slug: "other", Pair: "/p/other", RunID: "r2", PID: 111, StartTime: "t1"}
			if _, err := store.TryAcquire("main", other); err != nil {
				t.Fatalf("take the lock for the other run: %v", err)
			}
			fx.fz.guard = newParentGuard(fx.deps)
			// The other run frees the lock while the run waits for it.
			fx.fz.guard.sleep = func(context.Context, time.Duration) error {
				if tt.whileWaiting != nil {
					tt.whileWaiting(&parent, &fx.head)
				}
				_, err := store.Release("main", other)
				return err
			}
			fx.scriptGate(tt.gates...)
			if tt.refused {
				writeVerifyLog(t, fx.gate, `{"error":"the farm on septim takes no run of this hub","ok":false}`+"\n")
			}
			scripted := fx.gate.fake.onVerify
			var queue *landingqueue.Store
			if tt.landedDuringGate {
				queue = &landingqueue.Store{Dir: t.TempDir(), Branch: "main", Alive: func(int, string) bool { return true }}
				fx.fz.deps.Queue = queue
				fx.fz.deps.RecordsHead = func() (string, error) { return "records-head", nil }
				fx.fz.deps.IsAncestor = func(sha, _ string) (bool, error) { return sha == "land1", nil }
			}
			var lockAtVerify []bool
			fx.gate.fake.onVerify = func() {
				record, found, _ := store.Read("main")
				lockAtVerify = append(lockAtVerify, found && record.Owner.Slug == "me")
				scripted()
				if tt.landedDuringGate {
					if err := queue.SetOutcome("me", landingqueue.OutcomeLanded, "land1"); err != nil {
						t.Errorf("land the run's entry: %v", err)
					}
				}
			}

			outcome, ptr := fx.call(t)

			if tt.landedDuringGate {
				if outcome != shedengine.Done || len(fx.merger.calls) != 0 || fx.sessionRoles() != "" {
					t.Errorf("Call() = %q with %d parent-side merge(s) and sessions %q; want Done, no merge and no fixer session",
						outcome, len(fx.merger.calls), fx.sessionRoles())
				}
				if _, found, _ := verifytree.ReadLandingFailure(fx.gate.paths); found {
					t.Error("the landing failure record outlived a landing that no gate judges")
				}
			} else {
				fx.requireLanded(t, outcome, ptr)
			}
			if !slices.Equal(lockAtVerify, tt.wantLockAtVerify) {
				t.Errorf("lock held at each verify = %v; want %v", lockAtVerify, tt.wantLockAtVerify)
			}
		})
	}
}
