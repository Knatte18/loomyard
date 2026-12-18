// hubtemplates_integration_test.go declares the hub templates that several tests or table rows of this package copy.
// Each template is built once per test binary, so a test that copies one starts with its pairs made.

package boardengine_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// reconcileTaskHub is the prime-anchored hub with the prime's records branch on origin and the published pair "task".
// The pair sits under the prime, with its code branch's upstream set and its records branch on origin.
var reconcileTaskHub = hubforge.Registration{
	Key:  "boardengine-reconcile-task",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		publishReconcilePairs(tb, h, "task")
	},
}

// reconcileTaskFinishedHub is the prime-anchored hub with the prime's records branch on origin and two published pairs.
// The pairs "task" and "finished" sit under the prime, in that order, each published as in reconcileTaskHub.
var reconcileTaskFinishedHub = hubforge.Registration{
	Key:  "boardengine-reconcile-task-finished",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		publishReconcilePairs(tb, h, "task", "finished")
	},
}

// pushedPairSlug is the slug of the pair pushedPairHub holds.
const pushedPairSlug = "pushedpair"

// pushedPairHub is the prime-anchored hub with the pair pushedPairSlug.
// A priming pair push has put both of the pair's branches on origin.
var pushedPairHub = hubforge.Registration{
	Key:  "boardengine-pushed-pair",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{pushedPairSlug}},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		location, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(pushedPairSlug))
		if err != nil {
			tb.Fatalf("ResolveWorktree: %v", err)
		}
		noSleep := fabricengine.SyncOptions{BackoffSleep: func(time.Duration) {}}
		if _, err := fabricengine.PushPairAnchored(location, noSleep, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded}); err != nil {
			tb.Fatalf("PushPairAnchored() priming push error = %v; want nil", err)
		}
	},
}
