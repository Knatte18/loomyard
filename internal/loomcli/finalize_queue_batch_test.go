// finalize_queue_batch_test.go drives a leader's landing batch over a copy of its registered hub template.
// Its flow gates and lands a chain of runs and leaves out a run that conflicts with the chain.
// It builds the chain again on a parent that moved, and moves nothing once a guard trips during the gate.
// The rules that take a run into a batch, leave it out or give the batch up are pinned at tier0 in internal/landingshed.

package loomcli

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// batchTemplate holds the runs of TestFinalizeQueue_ABatchLandsItsRuns.
// The work of clash also writes the file the work of six adds, with other content.
var batchTemplate = newQueueTemplate("loomcli-queue-batch", slices.Concat(
	plainRuns("one", "two", "three", "six"),
	[]queueRun{{slug: "clash", extra: "six.txt", extraContent: "clash's\n"}},
	plainRuns("ok", "moving", "movingwaiter", "guarded", "guardwaiter"),
)...)

// commitToParentStep is a shell step that commits on the parent checkout, as another writer of it would.
func (q *queueHub) commitToParentStep() string {
	prime := filepath.ToSlash(q.h.PrimeWorktree())
	return fmt.Sprintf("echo x >> '%[1]s/moved.txt' && git -C '%[1]s' add moved.txt && git -C '%[1]s' commit -q -m moved", prime)
}

// TestFinalizeQueue_ABatchLandsItsRuns covers how a leader gates and lands its batch over real git.
// Its steps run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_ABatchLandsItsRuns(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t, batchTemplate)

	// Each run of the batch then records and keeps its own chain commit.
	// The leader does so in its call, and each other member in its own.
	// The batch runs first, while the leader's branch holds every parent commit, so its task head stays.
	q.phase(t, "ThreeRunsLandWithOneGateRunOverTheDetachedChainCommitAndEachRecordsItsOwn", func(q *queueHub) {
		t := q.t
		q.join("two", true)
		q.join("three", true)
		gate, record := q.headGate("")
		deps := q.leader("one", 5, gate)
		seen := recordLandings(&deps)
		head := q.taskHead("one")
		var holders []string
		write := deps.WriteLedgerLanding
		deps.WriteLedgerLanding = func(slug, tip, records string) error {
			holder, _, err := deps.Lock.Store.Read(q.branch)
			if err != nil {
				t.Errorf("read the parent lock: %v", err)
			}
			holders = append(holders, holder.Owner.Slug)
			return write(slug, tip, records)
		}

		q.requireDone(deps)

		if want := []string{q.rev("HEAD") + " detached"}; !slices.Equal(recordedLines(t, record), want) {
			t.Errorf("gate runs = %q; want %q", recordedLines(t, record), want)
		}
		landings := q.landingsByRun()
		for slug, ref := range map[string]string{"one": "HEAD~2", "two": "HEAD~1", "three": "HEAD"} {
			if landings[slug].Tip != q.rev(ref) {
				t.Errorf("landing of %s = %+v; want its own commit %s", slug, landings[slug], q.rev(ref))
			}
		}
		if !slices.Equal(holders, []string{"one", "one", "one"}) {
			t.Errorf("lock holders at the ledger writes = %v; want the leader at all three", holders)
		}
		q.requireOnBranch("one", head)
		q.requireOutcome("two", landingqueue.OutcomeLanded)
		first, second, third := q.rev("HEAD~2"), q.rev("HEAD~1"), q.rev("HEAD")
		if !slices.Equal(seen.recorded, []string{first}) || !slices.Equal(seen.landed, []string{first}) {
			t.Errorf("leader recorded = %v, landed = %v; want %s", seen.recorded, seen.landed, first)
		}

		member := q.deps("two", true, "true")
		memberSeen := recordLandings(&member)
		var from string
		size := member.RecordLandedSize
		member.RecordLandedSize = func(base, landing string) error {
			from = q.rev(base)
			return size(base, landing)
		}

		q.requireDone(member)

		if !slices.Equal(memberSeen.recorded, []string{second}) || !slices.Equal(memberSeen.landed, []string{second}) || from != first {
			t.Errorf("member recorded = %v, landed = %v, size from %s; want %s measured from %s", memberSeen.recorded, memberSeen.landed, from, second, first)
		}
		q.requireRow("one", q.wantRow("one", first))
		q.requireRow("two", q.wantRow("two", second))

		last := q.deps("three", true, "true")
		lastSeen := recordLandings(&last)

		q.requireDone(last)

		if !slices.Equal(lastSeen.recorded, []string{third}) || !slices.Equal(lastSeen.landed, []string{third}) {
			t.Errorf("tip member recorded = %v, landed = %v; want %s", lastSeen.recorded, lastSeen.landed, third)
		}
		q.requireRow("three", q.wantRow("three", third))
	})

	q.phase(t, "AMemberConflictingWithTheChainGetsTheConflictOutcomeAndTheOthersLand", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.join("clash", true)
		q.join("ok", true)

		q.requireDone(q.leader("six", 5, "true"))

		q.requireOutcome("clash", landingqueue.OutcomeConflict)
		q.requireOutcome("ok", landingqueue.OutcomeLanded)
		if _, landed := q.landingsByRun()["clash"]; landed {
			t.Error("a landing of clash is recorded; want it left out of the chain")
		}
		if got := gitkit.Git(t, q.h.PrimeWorktree(), "show", "HEAD:six.txt"); !q.parentHolds("ok.txt") || q.parentHolds("clash.txt") || got != "six" {
			t.Errorf("parent holds ok = %v, clash = %v, six.txt = %q; want six and ok landed and clash left out",
				q.parentHolds("ok.txt"), q.parentHolds("clash.txt"), got)
		}
	})

	q.phase(t, "AParentMovedDuringTheGateIsRebuiltOnAndGatedAgain", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.join("movingwaiter", true)
		flag := filepath.ToSlash(filepath.Join(t.TempDir(), "moved"))
		gate, record := q.headGate(fmt.Sprintf("if [ ! -e '%[1]s' ]; then touch '%[1]s' && %[2]s; fi", flag, q.commitToParentStep()))

		q.requireDone(q.leader("moving", 5, gate))

		if got := detachedRuns(recordedLines(t, record)); got != 2 {
			t.Errorf("batch gate runs = %d; want 2", got)
		}
		if got := gitkit.Git(t, q.h.PrimeWorktree(), "log", "-1", "--format=%s", "HEAD~2"); got != "moved" {
			t.Errorf("subject under the landings = %q; want the commit that moved the parent", got)
		}
		q.requireOutcome("movingwaiter", landingqueue.OutcomeLanded)
	})

	// The leader's batch gate passes, and the lock guard then trips after the gate put the worktree back.
	q.phase(t, "AParentLockReleasedDuringTheBatchGateMovesNothing", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.join("guardwaiter", true)
		deps := q.leader("guarded", 5, "true")
		held := deps
		onRestore(&deps, func() {
			owner, err := held.Lock.Owner()
			if err != nil {
				t.Errorf("Owner(): %v", err)
			}
			if released, err := held.Lock.Store.Release(q.branch, owner); err != nil || !released {
				t.Errorf("Release() = %v, %v; want true", released, err)
			}
		})
		before := q.primeHead()

		outcome, pointer, err := q.call(deps)

		if err != nil || outcome != shedengine.Stuck {
			t.Fatalf("Call() = %q, %+v, %v; want Stuck", outcome, pointer, err)
		}
		if q.primeHead() != before {
			t.Errorf("prime head = %s; want it unmoved at %s", q.primeHead(), before)
		}
		q.requireOutcome("guardwaiter", "")
	})
}
