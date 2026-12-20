// dobbyrules_test.go tables the dobby's pure decisions over a hub:
// note triage, filing runs, owner archive, leftover pairs, the hub stop's split and the status worktrees.

package beamcli

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDobbyRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	status := func(s string) *string { return &s }
	check := func(name string, got, want any) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v; want %+v", got, want)
			}
		})
	}

	check("note/released", noteTriaged(noteFacts{kind: boardengine.KindNote}), true)
	check("note/draft", noteTriaged(noteFacts{kind: boardengine.KindNote, status: status("draft")}), true)
	check("note/done", noteTriaged(noteFacts{kind: boardengine.KindNote, status: status("done")}), false)
	check("note/recurring", noteTriaged(noteFacts{kind: boardengine.KindNote, recur: "weekly"}), false)
	check("note/task", noteTriaged(noteFacts{kind: boardengine.KindTask}), false)
	check("note/project", noteTriaged(noteFacts{kind: boardengine.KindProject}), false)

	check("filer/no run status", filingRunInFlight(filingRunFacts{}), false)
	for state, want := range map[runfsm.State]bool{
		runfsm.Landed:     false,
		runfsm.Cancelled:  false,
		runfsm.Halted:     false,
		runfsm.Paused:     false,
		runfsm.Cancelling: true,
		runfsm.Parked:     true,
		runfsm.Landing:    true,
		runfsm.Running:    true,
		runfsm.Starting:   true,
		runfsm.Queued:     true,
		runfsm.NoRun:      true,
	} {
		check("filer/"+string(state), filingRunInFlight(filingRunFacts{runStatus: true, state: state}), want)
	}

	check("owner/prime", ownerArchiveSlug(ownerArchiveFacts{worktree: "main", prime: "main"}), "")
	check("owner/beam", ownerArchiveSlug(ownerArchiveFacts{worktree: "wide", prime: "main"}), "wide")

	check("landed/nothing read", landedPairReason(landedPairFacts{}), "")
	check("landed/review stands", landedPairReason(landedPairFacts{reviewStands: true, tipsRead: true, landingOwed: true}), reviewPairStands)
	check("landed/tip missing", landedPairReason(landedPairFacts{tipsRead: true, landingOwed: true}), landedPairTipMissing)
	check("landed/landing owed", landedPairReason(landedPairFacts{tipsRead: true, onOrigin: true, landingOwed: true}), landedPairLandingOwed)
	check("landed/tips unread and owed", landedPairReason(landedPairFacts{landingOwed: true}), landedPairLandingOwed)
	check("landed/settled", landedPairReason(landedPairFacts{tipsRead: true, onOrigin: true}), "")

	check("leftover/landed", leftoverRequest(leftoverFacts{kind: dobbyengine.LeftoverLanded, slug: "x"}),
		pairteardown.Request{Slug: "x", Remote: true, Landed: true, Verdict: fabriclayout.EntryEnded})
	check("leftover/cancelled", leftoverRequest(leftoverFacts{kind: dobbyengine.LeftoverCancelled, slug: "x"}),
		pairteardown.Request{Slug: "x", Remote: true, Force: true, Verdict: fabriclayout.EntryEnded})
	check("leftover/halted review", leftoverRequest(leftoverFacts{kind: dobbyengine.LeftoverHaltedReview, slug: "x"}),
		pairteardown.Request{Slug: "x", Remote: true, Landed: true, RefuseWhenBusy: true, DropRunRecord: true})

	check("pair/no junction", isTaskPair(taskPairFacts{}), true)
	check("pair/no record", isTaskPair(taskPairFacts{junctionWired: true}), true)
	check("pair/no mark", isTaskPair(taskPairFacts{junctionWired: true, recordFound: true}), true)
	check("pair/beam", isTaskPair(taskPairFacts{junctionWired: true, recordFound: true, beamMark: true}), false)

	check("status/prime alone", statusWorktrees(statusFacts{prime: "main"}), []string{"main"})
	check("status/root-driven and self-driven beams", statusWorktrees(statusFacts{prime: "main", beams: []dobbyengine.BeamPair{
		{Slug: "rooted", RootDriven: true},
		{Slug: "wide"},
	}}), []string{"main", "wide"})
}
