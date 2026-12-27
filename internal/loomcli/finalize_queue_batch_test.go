// finalize_queue_batch_test.go holds the phase of the queued-Finalize flow that lands a leader's batch.
// Its phase gates and lands a chain of runs with one gate run, and a member then records and keeps its own commit.
// The rules that take a run into a batch, leave it out or give the batch up are pinned at tier0 in internal/landingshed.

package loomcli

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testcost"
)

// holdQueuedRun makes an action hold the landing of the queued run at pair, as the leader of deps reads that run.
func holdQueuedRun(deps *landingshed.Deps, pair string) {
	members := deps.MemberDeps
	deps.MemberDeps = func(path string) (landingshed.Deps, error) {
		member, err := members(path)
		if path == pair {
			member.Hold.Actions = func() ([]string, error) { return []string{"A1"}, nil }
		}
		return member, err
	}
}

// holdLeaderUnderLock makes an action hold the own landing of the leader of deps.
// The hold stands from the leader's commit of the parent's records until its wait for the hold.
// It returns the count of those waits, and fails the test for a wait with the parent lock of branch held.
func holdLeaderUnderLock(t *testing.T, deps *landingshed.Deps, branch, slug string) *int {
	written, waits := false, new(int)
	commit := deps.CommitParentRecords
	deps.CommitParentRecords = func() error {
		written = true
		return commit()
	}
	deps.Hold.Actions = func() ([]string, error) {
		if written && *waits == 0 {
			return []string{"A1"}, nil
		}
		return nil, nil
	}
	deps.Hold.ShowStatus = func(string) error { return nil }
	deps.Gather.Sleep = func(context.Context, time.Duration) error {
		*waits++
		if lockHeldBy(t, *deps, branch, slug) {
			t.Error("the parent lock is held during the wait for a held landing; want it free")
		}
		return nil
	}
	return waits
}

// aBatchLandsItsRuns covers how a leader gates and lands its batch over real git.
// The leader records and keeps its own chain commit in its call, and a member does the same in its own.
// The leader's branch holds every parent commit, so its task head stays.
// The gate rewrites a tracked file, as a package restore does with its lock file, and the leader's worktree ends clean.
// A queued run an action holds stays out of the batch.
// A hold on the leader's own landing sends it to its wait before the parent moves.
// What the leader's gate measured on the tree of the whole batch becomes the cost baseline.
func (q *queueHub) aBatchLandsItsRuns(t *testing.T) {
	q.phase(t, "ABatchLandsItsRunsWithOneGateRun", func(q *queueHub) {
		t := q.t
		q.join("two", true)
		q.join("three", true)
		q.join("waiting", true)
		gate, record := q.headGate("echo rewritten >> one.txt")
		deps := q.leader("one", 5, gate)
		holdQueuedRun(&deps, q.h.PairCodeWorktree("waiting"))
		waits := holdLeaderUnderLock(t, &deps, q.branch, "one")
		seen := recordLandings(&deps)
		head := q.taskHead("one")
		location, err := lymcwd.ResolveWorktree(q.h.PairCodeWorktree("one"))
		if err != nil {
			t.Fatal(err)
		}
		const pkg = "example.com/m/a"
		baselines := gateslot.BaselinesPath(hubgeom.GateDir(location))
		// measure keeps gitCalls as the leader's measurement of the tree of ref.
		measure := func(ref string, gitCalls int) {
			measured := []gateslot.Measurement{{Host: "neve", Costs: map[string]testcost.Cost{pkg: {Counts: testcost.Counts{GitCalls: gitCalls}}}}}
			if err := gateslot.KeepMeasurement(baselines, "one", gateslot.MeasuredTree{ID: q.rev(ref + "^{tree}")}, measured, time.Now()); err != nil {
				t.Errorf("KeepMeasurement(%s) = %v; want nil", ref, err)
			}
		}
		var holders []string
		write := deps.WriteLedgerLanding
		deps.WriteLedgerLanding = func(slug, tip, records string) error {
			// The parent holds the whole batch by now, and nothing is settled yet.
			if len(holders) == 0 {
				measure("HEAD", 284)
				measure("HEAD~2", 215)
			}
			holder, _, err := deps.Lock.Store.Read(q.branch)
			if err != nil {
				t.Errorf("read the parent lock: %v", err)
			}
			holders = append(holders, holder.Owner.Slug)
			return write(slug, tip, records)
		}

		q.requireDone(deps)

		// The chain after the leader's wait has the same tree and gets no second gate run,
		// so the landed commit need not be the gated one.
		runs := recordedLines(t, record)
		if len(runs) != 1 || detachedRuns(runs) != 1 {
			t.Fatalf("gate runs = %q; want one over a detached chain commit", runs)
		}
		if gated, _, _ := strings.Cut(runs[0], " "); q.rev(gated+"^{tree}") != q.rev("HEAD^{tree}") {
			t.Errorf("gated commit = %s; want one with the tree of the landed chain", gated)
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
		if *waits != 1 {
			t.Errorf("waits of the leader for its hold = %d; want 1", *waits)
		}
		q.requireOutcome("waiting", "")
		if landing, found := landings["waiting"]; found {
			t.Errorf("landing of the held run = %+v; want none", landing)
		}
		if err := q.store.Remove("waiting"); err != nil {
			t.Fatalf("Remove(waiting): %v", err)
		}
		q.requireOutcome("two", landingqueue.OutcomeLanded)
		first, second := q.rev("HEAD~2"), q.rev("HEAD~1")
		if !slices.Equal(seen.recorded, []string{first}) || !slices.Equal(seen.landed, []string{first}) {
			t.Errorf("leader recorded = %v, landed = %v; want %s", seen.recorded, seen.landed, first)
		}
		settled, err := gateslot.ReadBaselines(baselines)
		if err != nil {
			t.Fatal(err)
		}
		if baseline, found := settled.Of(pkg, 0, time.Now()); !found || baseline.Counts.GitCalls != 284 {
			t.Errorf("baseline after the batch = %+v, found %v; want the 284 git calls measured on the batch's tree", baseline.Counts, found)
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
	})
}
