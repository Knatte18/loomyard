// hubtemplates_integration_test.go declares the hub templates for the integration tests and the helpers they share.
// Each template is built once per test binary, and a copy of it starts with its pairs made.
// The helpers publish pairs, build board entries and write run records.

package boardengine_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// titledEntryJSON returns the board entry of the task slug under title, with extra appended to its fields.
func titledEntryJSON(slug, title, extra string) string {
	return fmt.Sprintf(`{"slug":%q,"title":%q,"kind":"task","labels":["bug"],"issues":[],"depends_on":[]%s}`, slug, title, extra)
}

// entryJSON returns the board entry of the task slug, titled by the slug, with extra appended to its fields.
func entryJSON(slug, extra string) string {
	return titledEntryJSON(slug, slug, extra)
}

// addPublishedPair adds the pair slug under the pair parent, where "" names the prime.
// It sets the code branch's upstream and puts the records branch on origin.
func addPublishedPair(tb testing.TB, h *hubforge.Hub, slug, parent string) {
	tb.Helper()
	hubforge.AddPairWith(tb, h, slug, fabricengine.AddOptions{Parent: parent})
	code, records := h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)
	gitkit.Git(tb, code, "branch", "--set-upstream-to=origin/"+gitkit.CurrentBranch(tb, code))
	gitkit.Git(tb, records, "push", "--set-upstream", "origin", gitkit.CurrentBranch(tb, records))
}

// publishReconcilePairs puts the prime's records branch of h on origin and adds the pairs under the prime in order.
func publishReconcilePairs(tb testing.TB, h *hubforge.Hub, pairs ...string) {
	tb.Helper()
	gitkit.Git(tb, h.PrimeRecords(), "push", "--set-upstream", "origin", gitkit.CurrentBranch(tb, h.PrimeRecords()))
	for _, slug := range pairs {
		addPublishedPair(tb, h, slug, "")
	}
}

// writeRunStatus writes the run record of slug at the worktree prime, standing at producer.
// Its history holds one finished row per name in history.
func writeRunStatus(tb testing.TB, prime *lymcwd.Location, slug, producer string, history ...string) {
	tb.Helper()
	rows := make([]shedengine.HistoryEntry, len(history))
	for i, row := range history {
		rows[i] = shedengine.HistoryEntry{Producer: row, Outcome: shedengine.Done}
	}
	err := state.UpdateJSON(shedrun.StatusFile(prime, slug), shedrun.StatusLock(prime, slug), func(shedengine.Status, bool) (shedengine.Status, error) {
		return shedengine.Status{CurrentProducer: producer, State: shedengine.StateRunning, History: rows}, nil
	})
	if err != nil {
		tb.Fatalf("write the run record of %s: %v", slug, err)
	}
}

// reconcileTaskHub is the prime-anchored hub with the prime's records branch on origin.
// It holds the pair "task" under the prime, with its code branch's upstream set and its records branch on origin.
var reconcileTaskHub = hubforge.Registration{
	Key:  "boardengine-reconcile-task",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		publishReconcilePairs(tb, h, "task")
	},
}

// reconcileTaskFinishedHub is the prime-anchored hub with the prime's records branch on origin.
// It holds the pairs "task" and "finished" under the prime, in that order.
// Each has its code branch's upstream set and its records branch on origin.
var reconcileTaskFinishedHub = hubforge.Registration{
	Key:  "boardengine-reconcile-task-finished",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		publishReconcilePairs(tb, h, "task", "finished")
	},
}

// pushedPairSlug is the slug of the pair pushedPairHub holds, whose code and records branches are on origin.
const pushedPairSlug = "pushedpair"

// pushedPairHub is the prime-anchored hub with one pair whose code and records branches are both on origin.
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
