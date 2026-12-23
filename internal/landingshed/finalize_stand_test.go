// finalize_stand_test.go covers a run that can only land alone while another run is queued.

package landingshed

import (
	"context"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestFinalize_StaysOutOfBatchesWhileItWaitsBehindQueuedRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fx := newFinalizeGateFixture(t)
	fx.fz.guard = newParentGuard(fx.deps)
	queue := &landingqueue.Store{Dir: t.TempDir(), Branch: "main", Alive: func(int, string) bool { return true }}
	if err := queue.Join(landingqueue.Entry{Slug: "other", TaskHead: "head"}); err != nil {
		t.Fatal(err)
	}
	fx.fz.deps.Queue = queue
	fx.fz.deps.RecordsHead = func() (string, error) { return "records-head", nil }
	fx.fz.deps.MemberDeps = func(string) (Deps, error) {
		return Deps{TaskHead: func() (string, error) { return "head", nil }}, nil
	}
	fx.head = "f1"
	fx.lineChange = fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a.go"}}
	fx.seed(t, FixerAttempts{Entry: 1, Spent: 1, Baseline: "t2", Judged: "f1"})
	fx.scriptGate(verifytree.Result{Status: verifytree.StatusPassed})
	sleeps := 0
	fx.fz.deps.Gather = GatherDeps{
		Now: func() time.Time { return gateMarkStart },
		Sleep: func(context.Context, time.Duration) error {
			sleeps++
			if _, held, err := fx.deps.Lock.Store.Read("main"); err != nil || held || len(fx.merger.calls) != 0 {
				t.Errorf("during the wait: parent lock held = %v, %v, parent-side merges = %d; want neither", held, err, len(fx.merger.calls))
			}
			if own, found, err := queue.Read("me"); err != nil || !found || own.Outcome != landingqueue.OutcomeFailed {
				t.Errorf("own queue entry during the wait = %+v, %v, %v; want the outcome no batch takes", own, found, err)
			}
			return queue.SetOutcome("other", landingqueue.OutcomeLanded, "c1")
		},
	}

	outcome, ptr := fx.call(t)

	fx.requireLanded(t, outcome, ptr)
	if sleeps != 1 {
		t.Errorf("sleeps before the landing = %d; want 1, until the queued run landed", sleeps)
	}
}
