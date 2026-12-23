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

func (r *upToDateResolver) Resolve(_ context.Context, _, tip string) (mergeresolve.Result, error) {
	merged := tip
	if merged == "" {
		merged = *r.local
	}
	upToDate := merged == r.last
	r.last = merged
	return resolved(upToDate), nil
}

// TestFinalize_PreVerifiesWhileAnotherRunHoldsTheLock pins the gate a run runs before it waits for a held parent lock.
// The run gates its lock-free merge with no lock held.
// Under the lock, a parent that did not move lands on that pass with no second gate,
// and a parent that moved during the wait is gated again.
// A failure runs the fixer before the lock, and the fixed head is gated again before the lock.
// A task head that moved during the wait is gated again under the lock.
// A failure of a run another holder's batch landed meanwhile runs no fixer, and the run finishes its landing.
// A run whose holder's young gate can still take it does not pre-verify.
// A gate that shows no failed run halts nothing and runs no fixer, and the run is gated under the lock.
func TestFinalize_PreVerifiesWhileAnotherRunHoldsTheLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failing := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}
	passing := verifytree.Result{Status: verifytree.StatusPassed}
	tests := []struct {
		name string
		// moves makes another landing move the parent to p2 while the run waits for the lock.
		moves bool
		// movesDuringGate makes another landing move the parent to p2 during the first verify.
		movesDuringGate bool
		// movesHead makes the task head move to t9 while the run waits for the lock, with the parent unmoved.
		movesHead bool
		// landedDuringGate makes a lock holder's batch land the run during the first verify.
		landedDuringGate bool
		// holderGateYoung gives the lock holder a gate mark that can still take a run that joins.
		holderGateYoung bool
		// refused makes the gate's log hold only the error envelope of a call the farm refused.
		refused bool
		// gates scripts the verifies in order; the last answers every later one.
		gates []verifytree.Result
		// fixed scripts one fixer turn that moves the task head to t3.
		fixed bool
		// wantLockAtVerify is whether the run held the parent lock at each verify.
		wantLockAtVerify []bool
		// wantLockAtTurn is whether the run held the parent lock at each fixer turn.
		wantLockAtTurn []bool
	}{
		{name: "an unmoved parent lands on the pre-verify's pass", gates: []verifytree.Result{passing}, wantLockAtVerify: []bool{false}},
		{name: "a parent that moved during the wait is gated under the lock", moves: true, gates: []verifytree.Result{passing}, wantLockAtVerify: []bool{false, true}},
		{
			name: "a failure is fixed and gated again before the lock", gates: []verifytree.Result{failing, passing}, fixed: true,
			wantLockAtVerify: []bool{false, false, false}, wantLockAtTurn: []bool{false},
		},
		{name: "a failure over a parent that moved during the gate is merged and gated again with no fixer", movesDuringGate: true, gates: []verifytree.Result{failing, passing}, wantLockAtVerify: []bool{false, false}},
		{name: "a task head moved during the wait is gated under the lock", movesHead: true, gates: []verifytree.Result{passing}, wantLockAtVerify: []bool{false, true}},
		{name: "a failure of a run landed during the gate runs no fixer", landedDuringGate: true, gates: []verifytree.Result{failing}, wantLockAtVerify: []bool{false}},
		{name: "a run the holder's young gate can take is gated under the lock alone", holderGateYoung: true, gates: []verifytree.Result{passing}, wantLockAtVerify: []bool{true}},
		{name: "a gate that shows no failed run is dropped and the run waits for the lock", refused: true, gates: []verifytree.Result{failing, passing}, wantLockAtVerify: []bool{false, true}},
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
			// The other run lands and frees the lock while the run waits for it.
			fx.fz.guard.sleep = func(context.Context, time.Duration) error {
				if tt.moves {
					parent = "p2"
				}
				if tt.movesHead {
					fx.head = "t9"
				}
				_, err := store.Release("main", other)
				return err
			}
			lockHeld := func() bool {
				record, found, _ := store.Read("main")
				return found && record.Owner.Slug == "me"
			}
			var lockAtVerify []bool
			fx.scriptGate(tt.gates...)
			if tt.refused {
				writeVerifyLog(t, fx.gate, `{"error":"the farm on septim takes no run of this hub","ok":false}`+"\n")
			}
			scripted := fx.gate.fake.onVerify
			var queue *landingqueue.Store
			if tt.landedDuringGate || tt.holderGateYoung {
				queue = &landingqueue.Store{Dir: t.TempDir(), Branch: "main", Alive: func(int, string) bool { return true }}
				fx.fz.deps.Queue = queue
				fx.fz.deps.RecordsHead = func() (string, error) { return "records-head", nil }
				fx.fz.deps.IsAncestor = func(sha, _ string) (bool, error) { return sha == "land1", nil }
			}
			if tt.holderGateYoung {
				mark := landingqueue.GateMark{Leader: "other", PID: other.PID, StartTime: other.StartTime, Members: []string{"other"}, TakesUntil: time.Now().Add(time.Hour)}
				if err := queue.WriteGateMark(mark); err != nil {
					t.Fatalf("mark the holder's gate: %v", err)
				}
			}
			fx.gate.fake.onVerify = func() {
				lockAtVerify = append(lockAtVerify, lockHeld())
				scripted()
				if tt.movesDuringGate {
					parent = "p2"
				}
				if tt.landedDuringGate {
					if err := queue.SetOutcome("me", landingqueue.OutcomeLanded, "land1"); err != nil {
						t.Errorf("land the run's entry: %v", err)
					}
				}
			}
			var lockAtTurn []bool
			if tt.fixed {
				fx.lineChange = fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a.go"}}
				fixerTurn := fx.turn(t, fixedReport, "t3")
				fx.seats.turns = []func(){func() {
					lockAtTurn = append(lockAtTurn, lockHeld())
					fixerTurn()
				}}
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
			if tt.refused && fx.sessionRoles() != "" {
				t.Errorf("sessions = %q; want none for a gate that judged no code", fx.sessionRoles())
			}
			if !slices.Equal(lockAtVerify, tt.wantLockAtVerify) {
				t.Errorf("lock held at each verify = %v; want %v", lockAtVerify, tt.wantLockAtVerify)
			}
			if !slices.Equal(lockAtTurn, tt.wantLockAtTurn) {
				t.Errorf("lock held at each fixer turn = %v; want %v", lockAtTurn, tt.wantLockAtTurn)
			}
		})
	}
}
