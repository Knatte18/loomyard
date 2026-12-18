// finalize_queue_batch_test.go drives a leader's landing batch over a copy of its registered hub template.
// Its flow gates and lands a chain of runs with one gate run, and each member then records and keeps its own commit.
// The rules that take a run into a batch, leave it out or give the batch up are pinned at tier0 in internal/landingshed.

package loomcli

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFinalizeQueue_ABatchLandsItsRuns covers how a leader gates and lands its batch over real git.
// Each run of the batch records and keeps its own chain commit, the leader in its call and each other member in its own.
// The leader's branch holds every parent commit, so its task head stays.
func TestFinalizeQueue_ABatchLandsItsRuns(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t, "one", "two", "three")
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
}
