// finalize_queue_bisect_test.go drives a failed batch gate over a copy of its registered hub template.
// Its flow lands the runs before the one a bisection blames and sends a culprit leader to its fixer.
// It keeps a worktree detached when the restore after the gate would lose a file.
// How a gate result routes the batch and each bisection step are pinned at tier0 in internal/landingshed.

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
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// bisectTemplate holds the runs of TestFinalizeQueue_AFailedBatchBisects.
// The work of third and of culprit also adds fail.txt, which fails the gate of failingGate.
var bisectTemplate = newQueueTemplate("loomcli-queue-bisect", slices.Concat(
	plainRuns("first", "second"),
	[]queueRun{{slug: "third", extra: "fail.txt", extraContent: "fail\n"}},
	plainRuns("fourth"),
	[]queueRun{{slug: "culprit", extra: "fail.txt", extraContent: "fail\n"}},
	plainRuns("waiting", "straying", "straywaiter"),
)...)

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

// TestFinalizeQueue_AFailedBatchBisects covers which run a failed batch gate blames and what then lands, over real git.
// The culprit leader's fixer step runs on spentFixerSeats.
// That is a stated exception to PATTERN-test-stand-ins, since no recorded session stand-in exists.
// Its steps run over one hub, one after another, so the test's subtests are not parallel.
func TestFinalizeQueue_AFailedBatchBisects(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	q := newQueueHub(t, bisectTemplate)

	q.phase(t, "ABatchWhoseThirdRunFailsLandsTheFirstTwo", func(q *queueHub) {
		t := q.t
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

	// A leader whose own work fails lands nothing and goes to its fixer over the chain's base merged in.
	q.phase(t, "ACulpritLeaderLandsNothingAndGoesToItsFixer", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.join("waiting", true)
		gate, record, _ := q.failingGate("culprit")
		deps := q.leader("culprit", 5, gate)
		// The sync brings the leader a parent commit it has not merged, which is the chain's base.
		beforeSync(&deps, q.pushUpstream("upstream.txt", "upstream\n"))
		var atFixer []string
		var base string
		seats := &spentFixerSeats{onRun: func() {
			atFixer = recordedLines(t, record)
			base = q.primeHead()
		}}
		deps.FixerSeats = seats

		q.requireLandingStop(deps)

		if q.parentHolds("fail.txt") || q.parentHolds("culprit.txt") || q.parentHolds("waiting.txt") {
			t.Errorf("parent holds fail = %v, culprit = %v, waiting = %v; want nothing of the batch landed",
				q.parentHolds("fail.txt"), q.parentHolds("culprit.txt"), q.parentHolds("waiting.txt"))
		}
		q.requireOutcome("culprit", landingqueue.OutcomeFailed)
		q.requireOutcome("waiting", "")
		if seats.runs == 0 || len(atFixer) == 0 || detachedRuns(atFixer) != len(atFixer) {
			t.Fatalf("fixer runs = %d, gate runs before its first turn = %q; want the fixer reached after batch runs alone", seats.runs, atFixer)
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

	q.phase(t, "AGateLeavingAFileTheRestoreRefusesIsStuckWithTheMarkerKept", func(q *queueHub) {
		t := q.t
		q.clearQueue()
		q.join("straywaiter", true)

		outcome, pointer, err := q.call(q.leader("straying", 5, "echo stray > stray.txt"))

		if err != nil || outcome != shedengine.Stuck || !strings.Contains(pointer.Reason, "stray.txt") || !strings.Contains(pointer.Reason, "lym loom resume") {
			t.Fatalf("Call() = %q, %+v, %v; want Stuck naming stray.txt and the resume", outcome, pointer, err)
		}
		state, err := fabricengine.ReadDetachState(q.location("straying"))
		if err != nil || !state.Detached || !state.Marker {
			t.Errorf("worktree of straying = %+v, %v; want it detached with its marker", state, err)
		}
	})
}
