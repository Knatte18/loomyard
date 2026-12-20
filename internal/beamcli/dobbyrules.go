// dobbyrules.go holds the dobby's rules over a hub as pure decisions on facts their callers read.

package beamcli

import (
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/runfsm"
)

// noteFacts is what the triage reads of a board entry to decide whether it covers it.
type noteFacts struct {
	kind   string
	status *string
	recur  string
}

// noteTriaged reports whether the triage covers the entry, which it does for an open note that does not recur.
// A recurring note's work is the tasks it files.
func noteTriaged(f noteFacts) bool {
	return f.kind == boardengine.KindNote && !boardengine.IsDoneStatus(f.status) && f.recur == ""
}

// filingRunFacts is what the triage reads of a driver run that filed a note.
// state is meaningful only when runStatus is true.
type filingRunFacts struct {
	// runStatus reports whether the filer's board status is a run status.
	runStatus bool
	// state is the state the filer's records judge to.
	state runfsm.State
}

// filingRunInFlight reports whether the run that filed a note is still in flight:
// it holds a run status and has not landed, been cancelled, halted or paused.
func filingRunInFlight(f filingRunFacts) bool {
	if !f.runStatus {
		return false
	}
	switch f.state {
	case runfsm.Landed, runfsm.Cancelled, runfsm.Halted, runfsm.Paused:
		return false
	}
	return true
}

// ownerArchiveFacts names the worktree another machine owns and the hub's prime worktree.
type ownerArchiveFacts struct {
	worktree string
	prime    string
}

// ownerArchiveSlug returns the hold subject of the worktree: empty for the prime, else the worktree's name.
func ownerArchiveSlug(f ownerArchiveFacts) string {
	if f.worktree == f.prime {
		return ""
	}
	return f.worktree
}

// landedPairFacts is what is read of a landed run's pair before its teardown.
// The zero value of a fact not yet read keeps nothing.
type landedPairFacts struct {
	// reviewStands reports whether the branch or pull request the pair reviews still stands.
	reviewStands bool
	// tipsRead reports whether the pair's tips were checked against origin, and onOrigin what the check found.
	tipsRead bool
	onOrigin bool
	// landingOwed reports whether a landing the pair carries or holds is still owed.
	landingOwed bool
}

// landedPairReason returns why the landed run's pair stays, and "" when nothing read so far keeps it.
func landedPairReason(f landedPairFacts) string {
	switch {
	case f.reviewStands:
		return reviewPairStands
	case f.tipsRead && !f.onOrigin:
		return landedPairTipMissing
	case f.landingOwed:
		return landedPairLandingOwed
	}
	return ""
}

// leftoverFacts names a leftover pair and why it is left over.
type leftoverFacts struct {
	kind dobbyengine.LeftoverKind
	slug string
}

// leftoverRequest returns the teardown request of a landed, cancelled or halted review run's leftover pair.
// The pair's task branch on origin goes with it.
func leftoverRequest(f leftoverFacts) pairteardown.Request {
	request := pairteardown.Request{
		Slug:    f.slug,
		Remote:  true,
		Force:   f.kind == dobbyengine.LeftoverCancelled,
		Landed:  f.kind == dobbyengine.LeftoverLanded || f.kind == dobbyengine.LeftoverHaltedReview,
		Verdict: fabriclayout.EntryEnded,
	}
	if f.kind == dobbyengine.LeftoverHaltedReview {
		// The operator can resume a halted review after the view was read.
		// Its entry is not ended, so no verdict skips the driver checks, and a busy driver refuses the teardown.
		request.Verdict = ""
		request.RefuseWhenBusy = true
		request.DropRunRecord = true
	}
	return request
}

// taskPairFacts is what the hub stop reads of a pair's origin record.
type taskPairFacts struct {
	// junctionWired reports whether the pair has a _lym junction to read the record through.
	junctionWired bool
	recordFound   bool
	beamMark      bool
}

// isTaskPair reports whether the pair is a task pair rather than a beam:
// it has no junction, no origin record, or a record without the beam mark.
func isTaskPair(f taskPairFacts) bool {
	return !f.junctionWired || !f.recordFound || !f.beamMark
}

// statusFacts is the prime's worktree name and each local beam the status lists from.
type statusFacts struct {
	prime string
	beams []dobbyengine.BeamPair
}

// statusWorktrees returns the worktrees that run a dobby and an orch:
// the prime, then every beam that is not root-driven.
func statusWorktrees(f statusFacts) []string {
	worktrees := []string{f.prime}
	for _, beam := range f.beams {
		if !beam.RootDriven {
			worktrees = append(worktrees, beam.Slug)
		}
	}
	return worktrees
}
