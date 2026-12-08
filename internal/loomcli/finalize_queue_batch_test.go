// finalize_queue_batch_test.go drives a leader's landing batch over a hubforge hub with the production landing wiring.
// Each flow runs its phases one after another over one hub:
// how a batch takes, gates, leaves out and lands its runs.
// They also cover how it meets a parent that moves, and what it does when a guard or a restore fails.
// The rules that take a run into a batch or leave it out are pinned at tier0 in internal/landingshed.
// A phase that has a leader land a waiter lets the waiter land, so each phase that needs one adds its own;
// a phase that leaves the waiter in the queue reuses it.

package loomcli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// commitToParentStep is a shell step that commits on the parent checkout, as another writer of it would.
func (q *queueHub) commitToParentStep() string {
	prime := filepath.ToSlash(q.h.PrimeWorktree())
	return fmt.Sprintf("echo x >> '%[1]s/moved.txt' && git -C '%[1]s' add moved.txt && git -C '%[1]s' commit -q -m moved", prime)
}

// amendMember changes the seams a batch builds for the run slug.
func amendMember(deps *landingshed.Deps, slug string, amend func(*landingshed.Deps)) {
	build := deps.MemberDeps
	deps.MemberDeps = func(pair string) (landingshed.Deps, error) {
		member, err := build(pair)
		if err == nil && member.Slug == slug {
			amend(&member)
		}
		return member, err
	}
}

// stallOnce returns a gate step that sleeps a minute on its first run alone, and the file that run creates as it starts.
func stallOnce(t *testing.T) (step, started string) {
	t.Helper()
	started = filepath.ToSlash(filepath.Join(t.TempDir(), "started"))
	return fmt.Sprintf(`if [ ! -e '%[1]s' ]; then touch '%[1]s'; sleep 60; fi`, started), started
}

// callJoiningWhileYoung calls the Finalize of deps and runs join while the gate that created started is young.
// It runs join once the leader's watch of the queue polled after that gate started.
// It returns the call's outcome and error.
func callJoiningWhileYoung(t *testing.T, deps landingshed.Deps, started string, join func()) (shedengine.Outcome, error) {
	t.Helper()
	deps.Config.BatchRestartMin = 1
	gateYoung := make(chan struct{}, 1)
	deps.Gather.Sleep = func(ctx context.Context, d time.Duration) error {
		if _, err := os.Stat(started); err == nil {
			select {
			case gateYoung <- struct{}{}:
			default:
			}
		}
		return shortLockPoll(ctx, d)
	}
	fz, err := landingshed.NewFinalize(deps)
	if err != nil {
		t.Fatalf("NewFinalize() error = %v", err)
	}
	type called struct {
		outcome shedengine.Outcome
		err     error
	}
	done := make(chan called, 1)
	go func() {
		outcome, _, err := fz.Call(context.Background())
		done <- called{outcome, err}
	}()

	select {
	case <-gateYoung:
		join()
	case got := <-done:
		t.Fatalf("Call() = %q, %v before its gate was young; want it still gating", got.outcome, got.err)
	}
	got := <-done
	return got.outcome, got.err
}

// TestFinalizeQueue_LandsABatch covers which runs a leader's batch takes and how it gates and lands them.
// Its phases run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_LandsABatch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	// Each run of the batch then records and keeps its own chain commit.
	// The leader does so in its call, and each other member in its own.
	q.phase(t, "ThreeRunsLandWithOneGateRunOverTheDetachedChainCommitAndEachRecordsItsOwn", func(q *queueHub) {
		t := q.t
		q.addWorked("one", "two", "three")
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

	// A run that joins while a lone leader's gate is young stops that gate,
	// and the leader gates once more, over the chain that lands both runs.
	q.phase(t, "ARunJoiningWhileALoneLeadersGateIsYoungLandsInItsBatch", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("lone", "late")
		stall, started := stallOnce(t)
		gate, record := q.headGate(stall)

		outcome, err := callJoiningWhileYoung(t, q.leader("lone", 5, gate), started, func() { q.join("late", true) })

		if err != nil || outcome != shedengine.Done {
			t.Fatalf("Call() = %q, %v; want Done", outcome, err)
		}
		if want := []string{q.rev("HEAD") + " detached"}; !slices.Equal(recordedLines(t, record), want) {
			t.Errorf("gate runs = %q; want one, over the chain commit, %q", recordedLines(t, record), want)
		}
		if landings := q.landingsByRun(); landings["lone"].Tip != q.rev("HEAD~1") {
			t.Errorf("landing of lone = %+v; want its own commit %s", landings["lone"], q.rev("HEAD~1"))
		}
		q.requireOutcome("late", landingqueue.OutcomeLanded)
		q.requireDone(q.deps("late", true, "true"))
	})

	// The parent moves between the leader's merge with no lock and its lock,
	// so the merge under the lock moves the leader's task head past the one its entry joined with.
	q.phase(t, "ARunJoiningALoneLeaderWhoseLockedMergeMovedItsHeadLandsWithItInOneChainGate", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("merging", "mergelate")
		stall, started := stallOnce(t)
		gate, record := q.headGate(stall)
		deps := q.leader("merging", 5, gate)
		beforeSync(&deps, q.pushUpstream("upstream.txt", "upstream\n"))

		outcome, err := callJoiningWhileYoung(t, deps, started, func() { q.join("mergelate", true) })

		if err != nil || outcome != shedengine.Done {
			t.Fatalf("Call() = %q, %v; want Done", outcome, err)
		}
		if want := []string{q.rev("HEAD") + " detached"}; !slices.Equal(recordedLines(t, record), want) {
			t.Errorf("gate runs = %q; want one, over the chain commit, %q", recordedLines(t, record), want)
		}
		for _, name := range []string{"upstream.txt", "merging.txt", "mergelate.txt"} {
			if !q.parentHolds(name) {
				t.Errorf("the parent lacks %s; want the upstream commit and both runs landed", name)
			}
		}
		q.requireOutcome("mergelate", landingqueue.OutcomeLanded)
		q.requireDone(q.deps("mergelate", true, "true"))
	})

	// A cancelled chain gate returns no verdict, so the batch it stopped is gated again and never landed on it.
	q.phase(t, "ARunJoiningWhileABatchsChainGateIsYoungLandsInTheRebuiltChain", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("chainlead", "chainwait", "chainlate")
		q.join("chainwait", true)
		stall, started := stallOnce(t)
		gate, record := q.headGate(stall)

		outcome, err := callJoiningWhileYoung(t, q.leader("chainlead", 5, gate), started, func() { q.join("chainlate", true) })

		if err != nil || outcome != shedengine.Done {
			t.Fatalf("Call() = %q, %v; want Done", outcome, err)
		}
		if want := []string{q.rev("HEAD") + " detached"}; !slices.Equal(recordedLines(t, record), want) {
			t.Errorf("gate runs = %q; want one completed, over the three-run chain commit, %q", recordedLines(t, record), want)
		}
		if landings := q.landingsByRun(); landings["chainlead"].Tip != q.rev("HEAD~2") {
			t.Errorf("landing of chainlead = %+v; want its own commit %s", landings["chainlead"], q.rev("HEAD~2"))
		}
		for _, slug := range []string{"chainwait", "chainlate"} {
			q.requireOutcome(slug, landingqueue.OutcomeLanded)
			q.requireDone(q.deps(slug, true, "true"))
		}
	})

	q.phase(t, "WithoutSquashEachLandingCommitKeepsItsTaskHead", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("four", "five")
		q.join("five", false)
		deps := q.deps("four", false, "true")
		deps.Config.BatchMax = 5
		heads := map[string]string{"HEAD~1": q.taskHead("four"), "HEAD": q.taskHead("five")}

		q.requireDone(deps)

		for commit, head := range heads {
			parents := strings.Fields(gitkit.Git(t, q.h.PrimeWorktree(), "log", "-1", "--format=%P", commit))
			if len(parents) != 2 || parents[1] != head {
				t.Errorf("parents of %s = %v; want two, the second %s", commit, parents, head)
			}
		}
	})

	// A run whose work conflicts with the chain gets the conflict outcome, and one whose work the chain holds gets none.
	// One whose fixer change a landing-time read finds is left out, with the others landed.
	q.phase(t, "AMemberConflictingWithTheChainGetsTheConflictOutcomeAndTheOthersAreLeftOutOrLanded", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("six", "fixed", "ok")
		// Each run commits six.txt in place of its own work: clash with other content, echo with the leader's.
		for slug, content := range map[string]string{"clash": "clash's\n", "echo": "six\n"} {
			q.addRun(slug, "", false)
			gitkit.CommitFile(t, q.h.PairCodeWorktree(slug), "six.txt", content, "the work of "+slug)
		}
		for _, slug := range []string{"clash", "echo", "fixed", "ok"} {
			q.join(slug, true)
		}
		q.recordFixerChange("fixed")

		q.requireDone(q.leader("six", 5, "true"))

		for slug, want := range map[string]landingqueue.Outcome{"clash": landingqueue.OutcomeConflict, "echo": "", "fixed": "", "ok": landingqueue.OutcomeLanded} {
			q.requireOutcome(slug, want)
		}
		for _, slug := range []string{"clash", "echo", "fixed"} {
			if _, landed := q.landingsByRun()[slug]; landed {
				t.Errorf("a landing of %s is recorded; want it left out of the chain", slug)
			}
		}
		if !q.parentHolds("six.txt") || !q.parentHolds("ok.txt") || q.parentHolds("fixed.txt") || q.parentHolds("clash.txt") {
			t.Errorf("parent holds six = %v, ok = %v, fixed = %v, clash = %v; want six and ok landed and the others left out",
				q.parentHolds("six.txt"), q.parentHolds("ok.txt"), q.parentHolds("fixed.txt"), q.parentHolds("clash.txt"))
		}
	})
}

// TestFinalizeQueue_BatchLeavesOutRuns covers the runs a leader's batch leaves out:
// a chain shorter than two and every member that cannot land.
// Its phases run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_BatchLeavesOutRuns(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	q.phase(t, "AChainShorterThanTwoLandsTheLeaderAloneWithNoBatchGate", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("seven", "sevenclash")
		gitkit.CommitFile(t, q.h.PairCodeWorktree("sevenclash"), "seven.txt", "clash's\n", "work that conflicts with seven")
		q.join("sevenclash", true)
		gate, record := q.headGate("")

		q.requireDone(q.leader("seven", 5, gate))

		if lines := recordedLines(t, record); len(lines) != 1 || detachedRuns(lines) != 0 {
			t.Errorf("gate runs = %q; want one over the task branch", lines)
		}
		q.requireOutcome("sevenclash", landingqueue.OutcomeConflict)
	})

	// One batch meets every cause that leaves a member out, each in a member of its own, beside members that stand.
	// The batch takes members in join order up to its size, so the last member joined is not taken.
	// A cause read after the batch was taken is met once the first gate put the worktree back.
	q.phase(t, "ABatchLeavesOutEveryMemberThatCannotLandAndLandsTheStandingOnesUpToItsSize", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		standing := []string{"stand", "standtoo"}
		pairs := []string{"ended", "foreign", "unjudged", "paused", "moved", "orphan", "behind"}
		// elsewhere is a beam owned on origin alone, and blocked a pawl beam with a pair still working under it.
		beams := []string{"elsewhere", "blocked"}
		q.addWorked(slices.Concat([]string{"lead", "late", "homeless"}, standing, pairs)...)
		for _, beam := range beams {
			q.addRun(beam, "", true)
			q.work(beam)
		}
		q.addRun("child", "blocked", false)
		seed := shedrun.Seed{Recipe: shedrun.RecipePawl, Driver: shedrun.DriverGo}
		if err := shedrun.WriteSeed(q.location("blocked"), shedrun.SelfRunID, seed); err != nil {
			t.Fatalf("WriteSeed: %v", err)
		}
		leftOut := slices.Concat([]string{"homeless"}, pairs, beams, []string{"late"})
		for _, slug := range slices.Concat(standing, leftOut) {
			q.join(slug, true)
		}
		// The member whose pair is gone is passed over as the batch is taken, so it does not count toward the size.
		deps := q.leader("lead", 1+len(standing)+len(pairs)+len(beams), "true")

		// Origin ends only a run that has a batten run record in the prime.
		status := shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Run-Shed"}
		if err := state.WriteJSON(shedrun.StatusFile(q.h.Location, "ended"), shedrun.StatusLock(q.h.Location, "ended"), status); err != nil {
			t.Fatalf("write the batten run record: %v", err)
		}
		done := boardengine.StatusDone
		if err := q.board().SetStatusPushed("ended", &done); err != nil {
			t.Fatalf("SetStatusPushed: %v", err)
		}

		here, err := machinename.Name()
		if err != nil {
			t.Fatalf("machine name: %v", err)
		}
		amendMember(&deps, "foreign", func(member *landingshed.Deps) {
			owner := member.ParentOwner
			// The leader reads the same parent, so the board names the other machine for this member's read alone.
			member.ParentOwner = func() (landingshed.ParentOwnership, error) {
				q.setOwners(boardengine.OwnerRequest{Machine: otherMachine, Prime: true, Takeover: true})
				defer q.setOwners(boardengine.OwnerRequest{Machine: here, Prime: true, Takeover: true})
				return owner()
			}
		})

		homeless, _ := q.queued("homeless")
		homeless.Pair = t.TempDir()
		if err := q.store.Join(homeless); err != nil {
			t.Fatalf("Join(homeless): %v", err)
		}

		gitkit.Git(t, q.h.PairCodeWorktree("behind"), "push", "-q", "-u", "origin", "HEAD")
		behind := q.taskHead("behind")
		clone := q.clone(q.h.CodeBare, q.branches["behind"])
		gitkit.CommitFile(t, clone, "remote.txt", "remote\n", "work pushed from elsewhere")
		gitkit.Git(t, clone, "push", "-q")

		// The causes that come after the batch was taken.
		q.setPullRequestMode("unjudged", beamsetting.PullRequestOff)
		unjudged := configengine.ConfigFile(q.location("unjudged").AnchorPath(), beamsetting.Module)
		geometry, err := hubgeom.PauseGeometry(q.location("paused"))
		if err != nil {
			t.Fatalf("PauseGeometry: %v", err)
		}
		owner := exec.Command("sleep", "300")
		if err := owner.Start(); err != nil {
			t.Fatalf("start the owner process: %v", err)
		}
		stop := sync.OnceFunc(func() {
			_ = owner.Process.Kill()
			_ = owner.Wait()
		})
		t.Cleanup(stop)
		orphan, _ := q.queued("orphan")
		orphan.PID = owner.Process.Pid
		orphan.StartTime, _ = proc.StartTime(orphan.PID)
		if err := q.store.Join(orphan); err != nil {
			t.Fatalf("Join(orphan): %v", err)
		}
		onRestore(&deps, func() {
			permkit.Chmod(t, unjudged, 0)
			now := time.Now()
			if _, err := pauserecord.Update(geometry.RecordPath, now, func(record *pauserecord.Record) error {
				record.Live = append(record.Live, pauserecord.Entry{Scope: "paused", PausedAt: now, GraceEnd: now.Add(time.Hour)})
				return nil
			}); err != nil {
				t.Errorf("write the pause record: %v", err)
			}
			gitkit.CommitFile(t, q.h.PairCodeWorktree("moved"), "late.txt", "late\n", "work after the batch was taken")
			stop()
		})
		q.takeOverOnOriginOnly("elsewhere")

		q.requireDone(deps)

		for _, slug := range append([]string{"lead"}, standing...) {
			if !q.parentHolds(slug + ".txt") {
				t.Errorf("the parent lacks the work of %s; want it landed", slug)
			}
		}
		for _, slug := range standing {
			q.requireOutcome(slug, landingqueue.OutcomeLanded)
		}
		for _, slug := range leftOut {
			if q.parentHolds(slug + ".txt") {
				t.Errorf("the parent holds the work of %s; want it left out", slug)
			}
			q.requireOutcome(slug, "")
		}
		if got := q.taskHead("behind"); got != behind {
			t.Errorf("task head of behind = %s; want it unmoved at %s", got, behind)
		}
	})
}

// TestFinalizeQueue_BatchMeetsAMovingParent covers a batch whose leader's gate, fixer record or parent changes under it.
// Its phases run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_BatchMeetsAMovingParent(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	// The leader's fixer change passed its pre-verify while another run held the lock,
	// and that run's landing then moved the parent, so the pass no longer stands.
	q.phase(t, "ALeaderWhoseFixerChangePassedItsPreVerifyLandsAWaiterInOneBatchGate", func(q *queueHub) {
		t := q.t
		q.addWorked("pre", "prewaiter")
		q.commitOnParent("base.txt", "base\n")
		q.pushParent()
		q.join("prewaiter", true)
		gate, record := q.headGate("")
		deps := q.leader("pre", 5, gate)
		deps.Config.FinalizeFixMaxLines = 100
		// The fixture has no plan, which counts every file as a test file; a recipe with no plan row matches by name.
		deps.IsTestFile = langtable.Shipped().IsAnyTestFile
		pair := q.location("pre")
		head := q.taskHead("pre")
		fixed := landingshed.FixerAttempts{Spent: 1, Baseline: gitkit.RevParse(t, pair.WorktreePath(), "HEAD^"), Judged: head, JudgedSpent: 1}
		if err := landingshed.WriteFixerAttempts(landingshed.FixerAttemptsPath(loomengine.LoomDurableDir(pair), loomshed.NameFinalize), fixed); err != nil {
			t.Fatalf("WriteFixerAttempts(pre): %v", err)
		}
		q.enqueue("pre", landingqueue.OutcomeFailed, head)
		self := proc.SelfRecord()
		other := parentlock.Owner{Slug: "other", Pair: t.TempDir(), RunID: "other", PID: self.PID, StartTime: self.StartTime}
		if attempt, err := deps.Lock.Store.TryAcquire(q.branch, other); err != nil || !attempt.Granted {
			t.Fatalf("TryAcquire() = %+v, %v; want the lock granted to the other run", attempt, err)
		}
		paused := deps.Lock.PauseRequested
		deps.Lock.PauseRequested = func() (bool, error) {
			if lockHeldBy(t, deps, q.branch, "other") {
				q.commitOnParent("other.txt", "other\n")
				q.pushParent()
				if _, err := deps.Lock.Store.Release(q.branch, other); err != nil {
					t.Errorf("Release() = %v", err)
				}
			}
			return paused()
		}

		q.requireDone(deps)

		lines := recordedLines(t, record)
		if len(lines) != 2 || strings.HasSuffix(lines[0], " detached") || !strings.HasSuffix(lines[1], " detached") {
			t.Errorf("gate runs = %q; want the pre-verify on the branch, then one run over the batch's chain commit", lines)
		}
		if !q.parentHolds("pre.txt") || !q.parentHolds("prewaiter.txt") {
			t.Errorf("parent holds pre = %v, prewaiter = %v; want both landed", q.parentHolds("pre.txt"), q.parentHolds("prewaiter.txt"))
		}
		// The leader leaves the queue when it lands, so its landing is read from the ledger.
		if _, found := q.landingsByRun()["pre"]; !found {
			t.Errorf("ledger landings = %+v; want one recorded for the leader", q.landingsByRun())
		}
		if _, found := q.queued("pre"); found {
			t.Errorf("the leader's queue entry is still present; want it left")
		}
		q.requireOutcome("prewaiter", landingqueue.OutcomeLanded)
	})

	// The fix review runs with the lock freed, so the leader's own entry is kept out of other batches before it.
	q.phase(t, "ALeaderHoldingAFixerChangeLeadsNoBatchAndItsEntryFailsBeforeTheFixReview", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("fixlead", "fixwaiter")
		q.join("fixwaiter", true)
		deps := q.leader("fixlead", 5, "true")
		q.recordFixerChange("fixlead")

		q.requireLandingStop(deps)

		if q.parentHolds("fixlead.txt") || q.parentHolds("fixwaiter.txt") {
			t.Errorf("parent holds fixlead = %v, fixwaiter = %v; want neither landed", q.parentHolds("fixlead.txt"), q.parentHolds("fixwaiter.txt"))
		}
		q.requireOutcome("fixlead", landingqueue.OutcomeFailed)
		q.requireOutcome("fixwaiter", "")
	})

	q.phase(t, "AParentMovedDuringTheGateIsRebuiltOnAndGatedAgain", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("moving", "movingwaiter")
		q.join("movingwaiter", true)
		flag := filepath.ToSlash(filepath.Join(t.TempDir(), "moved"))
		gate, record := q.headGate(fmt.Sprintf("if [ ! -e '%[1]s' ]; then touch '%[1]s' && %[2]s; fi", flag, q.commitToParentStep()))
		deps := q.leader("moving", 5, gate)

		q.requireDone(deps)

		if got := detachedRuns(recordedLines(t, record)); got != 2 {
			t.Errorf("batch gate runs = %d; want 2", got)
		}
		if got := gitkit.Git(t, q.h.PrimeWorktree(), "log", "-1", "--format=%s", "HEAD~2"); got != "moved" {
			t.Errorf("subject under the landings = %q; want the commit that moved the parent", got)
		}
		q.requireOutcome("movingwaiter", landingqueue.OutcomeLanded)
	})
}

// TestFinalizeQueue_BatchGivenUpForItsLeader covers a batch given up so that its leader lands alone.
// The causes are a parent moved at every batch gate and a fast-forward holding the leader's work.
// A chain gate failing over budget alone is the third.
// Its phases run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_BatchGivenUpForItsLeader(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	// The waiter joins once and stays in the queue through the phases that land only their leader.
	q.phase(t, "AParentMovedAtEveryBatchGateLandsTheLeaderAloneAfterTheRebuilds", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("everymove", "waiter")
		q.join("waiter", true)
		gate, record := q.headGate("if ! git symbolic-ref -q HEAD >/dev/null; then " + q.commitToParentStep() + "; fi")
		deps := q.leader("everymove", 2, gate)

		q.requireDone(deps)

		lines := recordedLines(t, record)
		if detachedRuns(lines) != 3 || len(lines) != 4 {
			t.Errorf("gate runs = %q; want the batch gated three times and then the leader's own gate", lines)
		}
		if !q.parentHolds("everymove.txt") || q.parentHolds("waiter.txt") {
			t.Errorf("parent holds everymove = %v, waiter = %v; want the leader alone", q.parentHolds("everymove.txt"), q.parentHolds("waiter.txt"))
		}
		q.requireOutcome("waiter", "")
	})

	q.phase(t, "AFastForwardHoldingTheLeadersWorkTakesNoMember", func(q *queueHub) {
		t := q.t
		q.clearQueue("waiter")
		q.addWorked("upstreamed")
		push := q.pushUpstream("upstreamed.txt", "upstreamed\n")
		gate, record := q.headGate("")
		deps := q.leader("upstreamed", 5, gate)
		beforeSync(&deps, push)

		q.requireDone(deps)

		if lines := recordedLines(t, record); len(lines) != 0 || q.parentHolds("waiter.txt") {
			t.Errorf("gate runs = %q, parent holds waiter = %v; want no gate and no member", lines, q.parentHolds("waiter.txt"))
		}
		q.requireOutcome("waiter", "")
	})

	q.phase(t, "ABudgetOnlyChainGateGivesUpTheBatchWithNoBisectionOrFixerAndTheLeaderLandsAlone", func(q *queueHub) {
		t := q.t
		q.clearQueue("waiter")
		q.addWorked("budgeted")
		line := filepath.Join(t.TempDir(), "budget.log")
		if err := os.WriteFile(line, []byte("budget findings: example.com/m/slow; other failures: none; way forward: cut the tests\n"), 0o644); err != nil {
			t.Fatalf("write the budget line: %v", err)
		}
		// The gate fails over a chain commit alone, so the leader's own gate passes once the batch is given up.
		gate, record := q.headGate("")
		gate += fmt.Sprintf(`; if ! git symbolic-ref -q HEAD >/dev/null; then cat '%s'; exit 1; fi`, filepath.ToSlash(line))
		deps := q.leader("budgeted", 5, gate)
		seats := &spentFixerSeats{}
		deps.FixerSeats = seats

		q.requireDone(deps)

		lines := recordedLines(t, record)
		if len(lines) != 2 || detachedRuns(lines) != 1 || strings.HasSuffix(lines[1], " detached") {
			t.Errorf("gate runs = %q; want the chain alone, then the leader on its branch", lines)
		}
		if seats.runs != 0 {
			t.Errorf("fixer runs = %d; want none", seats.runs)
		}
		if !q.parentHolds("budgeted.txt") || q.parentHolds("waiter.txt") {
			t.Errorf("parent holds budgeted = %v, waiter = %v; want the leader alone", q.parentHolds("budgeted.txt"), q.parentHolds("waiter.txt"))
		}
		q.requireOutcome("waiter", "")
	})
}

// TestFinalizeQueue_BatchRecordsAndGuards covers what a batch records for its runs and how its landing guards fail.
// Its phases run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_BatchRecordsAndGuards(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	q.phase(t, "AMemberWithAnEarlierHeldRecordsCommitIsMarkedWithIt", func(q *queueHub) {
		t := q.t
		q.addWorked("lead", "held")
		heldRecords := gitkit.CommitFile(t, q.h.PairRecordsSibling("held"), "held.txt", "held\n", "records an earlier landing holds")
		standing := pushledger.Landing{Run: "held", Tip: q.primeHead(), RecordsCommit: heldRecords, ParentBranch: q.branch, At: time.Now()}
		if err := runpusher.RecordLanding(runpusher.LandingTarget(q.h.Location), standing, time.Now()); err != nil {
			t.Fatalf("RecordLanding: %v", err)
		}
		q.join("held", true)
		deps := q.leader("lead", 5, "true")
		var marked landingqueue.MoveMark
		write := deps.WriteLedgerLanding
		deps.WriteLedgerLanding = func(slug, tip, records string) error {
			if mark, found, err := q.store.ReadMark(); err == nil && found {
				marked = mark
			}
			return write(slug, tip, records)
		}

		q.requireDone(deps)

		if len(marked.Members) != 2 || marked.Members[1].Records != heldRecords {
			t.Errorf("move mark = %+v; want two holding %s", marked, heldRecords)
		}
	})

	q.phase(t, "AMemberDeletingADirectoryWithIgnoredOutputGatesAndRestoresClean", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.commitOnParent(".gitignore", "*.out\n")
		if err := os.MkdirAll(filepath.Join(q.h.PrimeWorktree(), "gen"), 0o755); err != nil {
			t.Fatalf("create gen: %v", err)
		}
		q.commitOnParent("gen/keep.txt", "keep\n")
		q.pushParent()
		q.addWorked("ignoring", "deleting")
		two := q.h.PairCodeWorktree("deleting")
		gitkit.Git(t, two, "rm", "-q", "-r", "gen")
		gitkit.Git(t, two, "commit", "-q", "-m", "delete gen")
		q.join("deleting", true)
		output := filepath.Join(q.h.PairCodeWorktree("ignoring"), "gen", "build.out")
		if err := os.WriteFile(output, []byte("built\n"), 0o644); err != nil {
			t.Fatalf("write the build output: %v", err)
		}
		gate, record := q.headGate("test ! -e gen")
		deps := q.leader("ignoring", 5, gate)
		head := q.taskHead("ignoring")

		q.requireDone(deps)

		if got := detachedRuns(recordedLines(t, record)); got != 1 || q.parentHolds("gen/keep.txt") {
			t.Errorf("batch gate runs = %d, parent holds gen = %v; want one run and gen deleted", got, q.parentHolds("gen/keep.txt"))
		}
		q.requireOnBranch("ignoring", head)
	})

	q.phase(t, "WithPushesSkippedABatchWritesNoLedgerLanding", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("skipping", "skipped")
		q.join("skipped", true)
		deps := q.leader("skipping", 5, "true")
		deps.PushSkipped = true

		q.requireDone(deps)
		member := q.deps("skipped", true, "true")
		member.PushSkipped = true
		q.requireDone(member)

		landings := q.landingsByRun()
		if _, found := landings["skipping"]; found || !q.parentHolds("skipped.txt") {
			t.Errorf("landings = %+v, parent holds skipped = %v; want none recorded and the batch landed", landings, q.parentHolds("skipped.txt"))
		}
		if _, found := landings["skipped"]; found {
			t.Errorf("landings = %+v; want none recorded for skipped", landings)
		}
		if !q.done("skipping") || !q.done("skipped") {
			t.Errorf("done: skipping = %v, skipped = %v; want both marked", q.done("skipping"), q.done("skipped"))
		}
	})

	// The leader's batch gate passes, and the guard then fails after the gate put the worktree back.
	// The leader runs again for the owner change, and the waiter stays queued through all three phases.
	q.phase(t, "AParentLockReleasedDuringTheBatchGateMovesNothing", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("guarded", "guardwaiter")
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

	q.phase(t, "AnOwnerChangedDuringTheBatchGateMovesNothing", func(q *queueHub) {
		t := q.t
		q.clearQueue("guardwaiter")
		here, err := machinename.Name()
		if err != nil {
			t.Fatalf("machine name: %v", err)
		}
		t.Cleanup(func() { q.setOwners(boardengine.OwnerRequest{Machine: here, Prime: true, Takeover: true}) })
		deps := q.leader("guarded", 5, "true")
		onRestore(&deps, func() { q.setOwners(boardengine.OwnerRequest{Machine: otherMachine, Prime: true, Takeover: true}) })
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

	q.phase(t, "AGateLeavingAFileTheRestoreRefusesIsStuckWithTheMarkerKept", func(q *queueHub) {
		t := q.t
		q.clearQueue("guardwaiter")
		q.addWorked("straying")
		deps := q.leader("straying", 5, "echo stray > stray.txt")

		outcome, pointer, err := q.call(deps)

		if err != nil || outcome != shedengine.Stuck || !strings.Contains(pointer.Reason, "stray.txt") || !strings.Contains(pointer.Reason, "lym loom resume") {
			t.Fatalf("Call() = %q, %+v, %v; want Stuck naming stray.txt and the resume", outcome, pointer, err)
		}
		state, err := fabricengine.ReadDetachState(q.location("straying"))
		if err != nil || !state.Detached || !state.Marker {
			t.Errorf("worktree of straying = %+v, %v; want it detached with its marker", state, err)
		}
	})
}
