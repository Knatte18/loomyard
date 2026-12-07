// finalize_queue_bisect_test.go drives a failed batch gate over a hubforge hub with the production landing wiring.
// Each flow runs its phases one after another over one hub.
// They cover which run the bisection blames, what lands then and when a gate halts it.
// How a gate result routes the batch, and what follows a bisection, is pinned at tier0 in internal/landingshed.

package loomcli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// failingGate returns a gate that fails on a tree holding fail.txt.
// It records the commit of each run, and whether the detach marker of the run leader stood, to the two returned files.
func (q *queueHub) failingGate(leader string) (gate, record, marks string) {
	q.t.Helper()
	marks = filepath.Join(q.t.TempDir(), "marks.log")
	marker := filepath.ToSlash(fabricengine.DetachMarkerPath(q.location(leader)))
	command, record := q.headGate(fmt.Sprintf("if [ -e '%s' ]; then echo marked; else echo unmarked; fi >> '%s'", marker, filepath.ToSlash(marks)))
	summary := gateslot.TierSummaryLine(gateslot.RunRecord{ExitCode: 1}, "/runs/tier0.log")
	return command + fmt.Sprintf("; git rev-parse HEAD; echo '%s'; test ! -e fail.txt", summary), record, marks
}

// addFailing adds the run slug, whose own work holds fail.txt.
func (q *queueHub) addFailing(slug string) {
	q.t.Helper()
	q.addWorked(slug)
	gitkit.CommitFile(q.t, q.h.PairCodeWorktree(slug), "fail.txt", "fail\n", "the failing work")
}

// TestFinalizeQueue_BisectsAFailedBatch covers which run a failed batch gate blames and what then lands.
// The culprit leader's fixer phases run on finalizingSeats, spentFixerSeats and fixingSeats.
// Those are a stated exception to PATTERN-test-stand-ins, since no recorded session stand-in exists.
// Its phases run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_BisectsAFailedBatch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	q.phase(t, "ABatchWhoseThirdRunFailsLandsTheFirstTwo", func(q *queueHub) {
		t := q.t
		q.addWorked("first", "second", "fourth")
		q.addFailing("third")
		for _, slug := range []string{"second", "third", "fourth"} {
			q.join(slug, true)
		}
		gate, record, marks := q.failingGate("first")
		deps := q.leader("first", 5, gate)

		q.requireDone(deps)

		lines := recordedLines(t, record)
		if len(lines) != 3 || detachedRuns(lines) != 3 {
			t.Fatalf("gate runs = %q; want the whole chain and two prefixes", lines)
		}
		if got := recordedLines(t, marks); !slices.Equal(got, []string{"marked", "marked", "marked"}) {
			t.Errorf("detach marker at each gate run = %v; want it standing", got)
		}
		landings := q.landingsByRun()
		for slug, ref := range map[string]string{"first": "HEAD~1", "second": "HEAD"} {
			if landings[slug].Tip != q.rev(ref) {
				t.Errorf("landing of %s = %+v; want %s", slug, landings[slug], q.rev(ref))
			}
		}
		for _, slug := range []string{"third", "fourth"} {
			if _, landed := landings[slug]; landed {
				t.Errorf("a landing of %s is recorded; want none", slug)
			}
		}
		third, _, _ := strings.Cut(lines[2], " ")
		if entry, _ := q.queued("third"); entry.Outcome != landingqueue.OutcomeFailed || entry.Commit != third {
			t.Errorf("entry of third = %+v; want failed on %s", entry, third)
		}
		q.requireOutcome("fourth", "")
		q.requireRestored("first")
		if failure, found, err := verifytree.ReadLandingFailure(verifytree.NewPaths(deps.WorktreeRoot, deps.VerifyDir)); err != nil || found {
			t.Errorf("landing failure record = %+v, %v, %v; want none", failure, found, err)
		}
	})

	// A leader whose own work fails lands nothing and goes to its fixer.
	// While the fixer runs the lock is free, so another leader's batch takes the waiting runs.
	q.phase(t, "ACulpritLeaderLandsNothingAndGoesToItsFixerWhileAnotherBatchLandsTheWaitingRuns", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addFailing("culprit")
		q.addWorked("waiting", "waitingtoo")
		q.join("waiting", true)
		q.join("waitingtoo", true)
		gate, record, _ := q.failingGate("culprit")
		deps := q.leader("culprit", 5, gate)
		// The sync brings the leader a parent commit it has not merged, which is the chain's base.
		beforeSync(&deps, q.pushUpstream("upstream.txt", "upstream\n"))
		var atFixer, taken []string
		var base string
		var landedAtFixer bool
		deps.FixerSeats = &finalizingSeats{first: func() {
			atFixer = recordedLines(t, record)
			base = q.primeHead()
			landedAtFixer = q.parentHolds("fail.txt") || q.parentHolds("waiting.txt")
			second := q.leader("waiting", 5, "true")
			build := second.BuildChain
			second.BuildChain = func(base string, links []fabricengine.ChainLink) (fabricengine.ChainResult, error) {
				for _, link := range links {
					taken = append(taken, link.Slug)
				}
				return build(base, links)
			}
			q.requireDone(second)
		}}

		q.requireLandingStop(deps)

		if landedAtFixer || q.parentHolds("fail.txt") || q.parentHolds("culprit.txt") {
			t.Errorf("work of the batch landed at the fixer's turn = %v, fail.txt on the parent = %v; want nothing of the culprit landed",
				landedAtFixer, q.parentHolds("fail.txt"))
		}
		q.requireOutcome("culprit", landingqueue.OutcomeFailed)
		q.requireOutcome("waitingtoo", landingqueue.OutcomeLanded)
		if !slices.Equal(taken, []string{"waiting", "waitingtoo"}) {
			t.Errorf("runs of the second batch = %v; want waiting and waitingtoo", taken)
		}
		if len(atFixer) == 0 || detachedRuns(atFixer) != len(atFixer) {
			t.Fatalf("gate runs before the fixer's turn = %q; want batch runs alone", atFixer)
		}
		merge, found, err := landingshed.ReadMergeRecord(deps.MergeRecordPath)
		if err != nil || !found || merge.MergedTip != base || merge.MergeCommit != q.taskHead("culprit") {
			t.Errorf("merge record = %+v, %v, %v; want the chain base %s merged", merge, found, err, base)
		}
		failure, found, err := verifytree.ReadLandingFailure(verifytree.NewPaths(deps.WorktreeRoot, deps.VerifyDir))
		if err != nil || !found {
			t.Fatalf("ReadLandingFailure() = %v, %v; want a record", found, err)
		}
		log, err := os.ReadFile(failure.LogPath)
		first, _, _ := strings.Cut(atFixer[len(atFixer)-1], " ")
		if err != nil || !strings.Contains(string(log), first) {
			t.Errorf("failure log %s = %q, %v; want the run over the first chain commit %s", failure.LogPath, log, err, first)
		}
		q.requireRestored("culprit")
	})

	q.phase(t, "ACulpritLeaderWhoseFixPassesLandsAlone", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addFailing("fixable")
		q.join("fourth", true)
		gate, _, _ := q.failingGate("fixable")
		deps := q.leader("fixable", 5, gate)
		deps.Config.FinalizeFixMaxLines = 100
		// The fixture has no plan, which counts every file as a test file; a recipe with no plan row matches by name.
		deps.IsTestFile = langtable.Shipped().IsAnyTestFile
		pair := q.h.PairCodeWorktree("fixable")
		deps.FixerSeats = fixingSeats{
			report: filepath.Join(deps.ScratchDir, loomshed.NameFinalize+"-fixer-report.md"),
			fix: func() {
				gitkit.Git(t, pair, "rm", "-q", "fail.txt")
				gitkit.Git(t, pair, "commit", "-q", "-m", "fix the failure")
			},
		}

		q.requireDone(deps)

		if !q.parentHolds("fixable.txt") || q.parentHolds("fail.txt") || q.parentHolds("fourth.txt") {
			t.Errorf("parent holds fixable = %v, fail = %v, fourth = %v; want the fixed leader alone", q.parentHolds("fixable.txt"), q.parentHolds("fail.txt"), q.parentHolds("fourth.txt"))
		}
		q.requireOutcome("fourth", "")
	})
}

// TestFinalizeQueue_BisectionStops covers a failed batch that stops short of a fixer.
// Its leader has no fixer attempt left, or its gates meet the memory pressure stop or fail over budget alone.
// Its fixer phases run on spentFixerSeats.
// That is a stated exception to PATTERN-test-stand-ins, since no recorded session stand-in exists.
// Its phases run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_BisectionStops(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t)

	q.phase(t, "ACulpritLeaderWithNoAttemptLeftStopsWithNoFixer", func(q *queueHub) {
		q.addFailing("spent")
		q.addWorked("fourth")
		q.join("fourth", true)
		gate, _, _ := q.failingGate("spent")
		deps := q.leader("spent", 5, gate)
		deps.Config.FinalizeFixAttempts = 0
		seats := &spentFixerSeats{}
		deps.FixerSeats = seats

		outcome, pointer, err := q.call(deps)

		if err != nil || outcome != shedengine.Stuck || !strings.Contains(pointer.Reason, "spent every attempt") || seats.runs != 0 {
			t.Errorf("Call() = %q, %+v, %v with %d fixer runs; want a spent stop and none", outcome, pointer, err, seats.runs)
		}
	})

	// The whole chain fails on its tests, then a prefix's run meets the memory pressure stop and halts the leader.
	q.phase(t, "AMemoryPressureStopMidBisectionHaltsTheLeaderBeforeAnyRunLands", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("pressured", "pressmember", "presstwo")
		q.join("pressmember", true)
		q.join("presstwo", true)
		pressure := filepath.Join(t.TempDir(), "pressure.log")
		if err := os.WriteFile(pressure, []byte(gateslot.MemoryPressureLine("tier1 (exit 1)")+"\n"), 0o644); err != nil {
			t.Fatalf("write the memory pressure line: %v", err)
		}
		flag := filepath.ToSlash(filepath.Join(t.TempDir(), "failed"))
		summary := gateslot.TierSummaryLine(gateslot.RunRecord{ExitCode: 1}, "/runs/tier0.log")
		gate, record := q.headGate("")
		gate += fmt.Sprintf("; if [ ! -e '%[1]s' ]; then touch '%[1]s'; echo '%[2]s'; exit 1; fi; cat '%[3]s'; exit 1", flag, summary, filepath.ToSlash(pressure))

		q.requireLandingStop(q.leader("pressured", 5, gate))

		if lines := recordedLines(t, record); len(lines) != 2 {
			t.Errorf("gate runs = %q; want the chain, then the prefix that met the memory pressure", lines)
		}
		for _, slug := range []string{"pressured", "pressmember", "presstwo"} {
			q.requireOutcome(slug, "")
		}
	})

	// The whole chain fails plainly, and a shorter prefix fails over budget alone, so the bisection gives the batch up.
	q.phase(t, "ABudgetOnlyBisectionPrefixGivesUpTheBatchWithNoFailedOutcomeOrFixer", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("budgeted", "budgetmember", "budgettwo")
		q.join("budgetmember", true)
		q.join("budgettwo", true)
		line := filepath.Join(t.TempDir(), "budget.log")
		if err := os.WriteFile(line, []byte("budget findings: example.com/m/slow; other failures: none; way forward: cut the tests\n"), 0o644); err != nil {
			t.Fatalf("write the budget line: %v", err)
		}
		gate, record := q.headGate("")
		gate += fmt.Sprintf(`; if ! git symbolic-ref -q HEAD >/dev/null; then if [ -e budgettwo.txt ]; then echo 'plain failure'; else cat '%s'; fi; exit 1; fi`, filepath.ToSlash(line))
		deps := q.leader("budgeted", 5, gate)
		seats := &spentFixerSeats{}
		deps.FixerSeats = seats

		q.requireDone(deps)

		lines := recordedLines(t, record)
		if len(lines) != 3 || detachedRuns(lines) != 2 || strings.HasSuffix(lines[2], " detached") {
			t.Errorf("gate runs = %q; want the chain, one prefix, then the leader on its branch", lines)
		}
		if seats.runs != 0 {
			t.Errorf("fixer runs = %d; want none", seats.runs)
		}
		if !q.parentHolds("budgeted.txt") || q.parentHolds("budgetmember.txt") || q.parentHolds("budgettwo.txt") {
			t.Errorf("parent holds budgeted = %v, budgetmember = %v, budgettwo = %v; want the leader alone",
				q.parentHolds("budgeted.txt"), q.parentHolds("budgetmember.txt"), q.parentHolds("budgettwo.txt"))
		}
		q.requireOutcome("budgetmember", "")
		q.requireOutcome("budgettwo", "")
	})

	// The whole chain's first gate run meets the memory pressure stop, so the leader halts with no bisection.
	q.phase(t, "AMemoryPressureStopOnTheFirstGateHaltsTheLeaderWithNoBisection", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.addWorked("firstpressed", "firstmember", "firsttwo")
		q.join("firstmember", true)
		q.join("firsttwo", true)
		pressure := filepath.Join(t.TempDir(), "pressure.log")
		if err := os.WriteFile(pressure, []byte(gateslot.MemoryPressureLine("tier1 (exit 1)")+"\n"), 0o644); err != nil {
			t.Fatalf("write the memory pressure line: %v", err)
		}
		gate, record := q.headGate("")
		gate += fmt.Sprintf("; cat '%s'; exit 1", filepath.ToSlash(pressure))

		q.requireLandingStop(q.leader("firstpressed", 5, gate))

		if lines := recordedLines(t, record); len(lines) != 1 {
			t.Errorf("gate runs = %q; want the chain alone", lines)
		}
		for _, slug := range []string{"firstpressed", "firstmember", "firsttwo"} {
			q.requireOutcome(slug, "")
		}
	})
}
