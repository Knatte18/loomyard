// reset.go decides what a `lym webster reset` refuses, which commit it moves to and which paths the run itself wrote.

package webstercore

import (
	"fmt"
	"slices"
	"strings"
)

// The reset targets, as the verb's --to flag spells them.
const (
	resetToStart         = "start"
	resetToPreFix        = "pre-fix"
	resetToReportHead    = "report-head"
	resetToLastBatchHead = "last-batch-head"
	resetToBatchStart    = "batch-start"
)

// resetToStartStep is the way-forward step that restarts the run.
// It is the fallback of every target that cannot move the branch.
const resetToStartStep = "run `lym webster reset --to start`"

// ResetRefusalKind names which rule refused a reset.
type ResetRefusalKind string

// The kinds of refusal a reset returns, one per rule.
const (
	resetBatchPairing    ResetRefusalKind = "batch pairing"
	resetBranchUnknown   ResetRefusalKind = "branch unknown"
	resetOffTaskBranch   ResetRefusalKind = "off the task branch"
	resetOnParentBranch  ResetRefusalKind = "on the parent branch"
	resetNoPreFixHead    ResetRefusalKind = "no pre-fix head"
	resetNoBatchHead     ResetRefusalKind = "no batch head"
	resetNoBatchStart    ResetRefusalKind = "no batch start"
	resetLaterBatchStart ResetRefusalKind = "later batch start"
	resetNotBegun        ResetRefusalKind = "not begun"
	resetTerminal        ResetRefusalKind = "terminal"
	resetLaterBegun      ResetRefusalKind = "later begun"
	resetLiveRecovery    ResetRefusalKind = "live recovery strand"
	resetUnreadable      ResetRefusalKind = "unreadable report"
	resetNotDescending   ResetRefusalKind = "not descending"
	resetMissingCommit   ResetRefusalKind = "missing commit"
	resetNoLatestHead    ResetRefusalKind = "no latest head"
	resetNotAncestor     ResetRefusalKind = "not an ancestor"
	resetForeignDirt     ResetRefusalKind = "foreign dirt"
)

// ResetRefusal is a reset that was refused before anything moved.
type ResetRefusal struct {
	// To is the target the refused reset named.
	To string
	// Kind names the rule that refused.
	Kind ResetRefusalKind
	// Reason says why, in words.
	Reason string
	// WayForward is the trailing way-forward clause, empty when Reason already ends in one.
	WayForward string
}

// Error implements error.
func (r *ResetRefusal) Error() string {
	text := fmt.Sprintf("webster: reset --to %s refused: %s", r.To, r.Reason)
	if r.WayForward != "" {
		text += "; " + r.WayForward
	}
	return text
}

func refuseReset(to string, kind ResetRefusalKind, reason string, steps ...string) *ResetRefusal {
	return &ResetRefusal{To: to, Kind: kind, Reason: reason, WayForward: WayForwardSteps(steps...)}
}

// ResetVerb returns the reset command for to, with --batch when batch is positive.
func ResetVerb(to string, batch int) string {
	if batch > 0 {
		return fmt.Sprintf("lym webster reset --to %s --batch %02d", to, batch)
	}
	return "lym webster reset --to " + to
}

// RefuseResetBatchPairing refuses a --batch value that does not fit the target, and returns nil when it fits.
// report-head and batch-start need a batch; every other known target takes none.
// An unknown target passes.
func RefuseResetBatchPairing(to string, batch int) *ResetRefusal {
	switch to {
	case resetToReportHead, resetToBatchStart:
		if batch <= 0 {
			return refuseReset(to, resetBatchPairing, "this target needs the batch to resolve against",
				fmt.Sprintf("re-run `lym webster reset --to %s --batch NN`", to))
		}
	case resetToStart, resetToPreFix, resetToLastBatchHead:
		if batch != 0 {
			return refuseReset(to, resetBatchPairing, fmt.Sprintf("--batch %d does not apply to this target", batch),
				fmt.Sprintf("re-run `lym webster reset --to %s` without --batch", to))
		}
	}
	return nil
}

// ResetBranchFacts is what was read about the task worktree's checked-out branch.
type ResetBranchFacts struct {
	// To is the reset's target.
	To string
	// Rerun is the way-forward step that repeats the reset.
	Rerun string
	// HasReader reports whether the checked-out branch can be read at all.
	HasReader bool
	// Branch is the checked-out branch.
	Branch string
	// ReadError is the text of the branch read's error, empty when the read answered.
	ReadError string
	// Parent is the parent branch, empty when its read did not answer.
	Parent string
}

// RefuseResetBranch refuses unless the worktree is on its task branch, and returns nil when it is.
// It refuses when the checked-out branch is unknown or cannot be read, and when it is the parent branch.
func RefuseResetBranch(f ResetBranchFacts) *ResetRefusal {
	refuse := func(kind ResetRefusalKind, reason string) *ResetRefusal {
		return refuseReset(f.To, kind, reason, "check out the task worktree's own branch with `git switch <task-branch>`", f.Rerun)
	}
	switch {
	case !f.HasReader:
		return refuse(resetBranchUnknown, "the checked-out branch is unknown")
	case f.ReadError != "":
		return refuse(resetOffTaskBranch, fmt.Sprintf("the worktree is not on the task branch (%s)", f.ReadError))
	case f.Parent != "" && f.Parent == f.Branch:
		return refuse(resetOnParentBranch, fmt.Sprintf("the worktree is on the parent branch %q, not the task branch", f.Branch))
	}
	return nil
}

// ResetBatch is what a reset reads of one batch's record.
type ResetBatch struct {
	// Number is the batch's number.
	Number int
	// Begun reports whether the run recorded the batch; the fields below are zero when it did not.
	Begun bool
	// Terminal reports whether the batch reached a terminal record, whose outcome Status names.
	Terminal bool
	Status   string
	// StartSHA is the commit the batch started from, empty when none was recorded.
	StartSHA string
	// Kind is how the batch runs, such as "recovery", and StrandGUID the strand it runs in.
	Kind       string
	StrandGUID string
}

// ResetRecordFacts is what the run recorded about a reset's target.
type ResetRecordFacts struct {
	// To is the reset's target.
	To string
	// Batch is the batch the reset names.
	Batch ResetBatch
	// PreFixRecorded reports whether the verify gate recorded a pre-fix head.
	PreFixRecorded bool
	// HeadRecorded reports whether any terminal batch recorded a head commit.
	HeadRecorded bool
	// LaterStarted numbers the batches after Batch that recorded a start commit, in run order.
	LaterStarted []int
	// LaterBegun numbers the batches after Batch that the run recorded at all, in run order.
	LaterBegun []int
	// ReedWired reports whether a strand's liveness can be read.
	ReedWired bool
	// StrandLive is whether the batch's strand is live, nil until read.
	StrandLive *bool
}

// ResetRecordStep is what follows from the recorded facts: a refusal, a read that is due, or neither.
type ResetRecordStep struct {
	// Refusal is set when the reset is refused.
	Refusal *ResetRefusal
	// ReadStrandLiveness asks for the facts again with StrandLive set.
	ReadStrandLiveness bool
}

// RefuseResetRecordedTarget refuses a reset whose target the run's record cannot support.
// The targets pre-fix, last-batch-head, batch-start and report-head each have rules; every other target passes.
func RefuseResetRecordedTarget(f ResetRecordFacts) ResetRecordStep {
	refuse := func(kind ResetRefusalKind, reason, step string) ResetRecordStep {
		return ResetRecordStep{Refusal: refuseReset(f.To, kind, reason, step)}
	}
	bs := f.Batch
	switch f.To {
	case resetToPreFix:
		if !f.PreFixRecorded {
			return refuse(resetNoPreFixHead, "the verify gate recorded no pre-fix head", "run `lym webster run`")
		}
	case resetToLastBatchHead:
		if !f.HeadRecorded {
			return refuse(resetNoBatchHead, "no batch recorded a head commit", resetToStartStep)
		}
	case resetToBatchStart:
		if bs.StartSHA == "" {
			return refuse(resetNoBatchStart, fmt.Sprintf("batch %d recorded no start commit", bs.Number), resetToStartStep)
		}
		if len(f.LaterStarted) > 0 {
			return refuse(resetLaterBatchStart,
				fmt.Sprintf("batch %d is not the run's last begun batch, so its start would discard the commits of batch %d", bs.Number, f.LaterStarted[0]),
				resetToStartStep)
		}
	case resetToReportHead:
		switch {
		case !bs.Begun:
			return refuse(resetNotBegun, fmt.Sprintf("batch %d is not begun", bs.Number), "check the batch number with `lym webster status`")
		case bs.Terminal:
			return refuse(resetTerminal, fmt.Sprintf("batch %d already reached a terminal record (%s)", bs.Number, bs.Status),
				"run `lym webster reset --to last-batch-head`")
		case len(f.LaterBegun) > 0:
			return refuse(resetLaterBegun,
				fmt.Sprintf("batch %d was begun after batch %d, so its report head is not the run's tip", f.LaterBegun[0], bs.Number),
				resetToStartStep)
		}
		if !f.ReedWired || bs.Kind != "recovery" || bs.StrandGUID == "" {
			break
		}
		if f.StrandLive == nil {
			return ResetRecordStep{ReadStrandLiveness: true}
		}
		if *f.StrandLive {
			return refuse(resetLiveRecovery, fmt.Sprintf("a recovery strand of batch %d is live", bs.Number),
				fmt.Sprintf("wait for its `lym webster recover-batch %02d` to finish, then re-run `%s`", bs.Number, ResetVerb(f.To, bs.Number)))
		}
	}
	return ResetRecordStep{}
}

// ResetTargetFacts is what was read to choose the commit a reset moves to.
type ResetTargetFacts struct {
	// To is the reset's target.
	To string
	// Starts lists the recorded start commits.
	Starts []string
	// Missing lists the commits absent from the repository:
	// the recorded starts for a reset to start, and every recorded commit otherwise.
	Missing []string
	// MissingClause names the absent commits and the way forward, for the refusal.
	MissingClause string
	// PreFixHead is the recorded pre-fix head, and PreFixExists whether the repository has it.
	PreFixHead   string
	PreFixExists bool
	// BatchStart is the start commit of the batch the reset names.
	BatchStart string
	// OldestStart is the recorded start that precedes all the others, empty when none does.
	OldestStart string
	// LatestHead is the recorded batch head that follows all the others, empty when none does.
	LatestHead string
}

// ResetTargetChoice is where a reset goes: exactly one field is set, or none when the commit is read elsewhere.
type ResetTargetChoice struct {
	// SHA is the commit to move to.
	SHA string
	// Refusal is set when the reset is refused.
	Refusal *ResetRefusal
	// ArchiveReason says why the start cannot be moved to, so the run record is archived and no branch moves.
	ArchiveReason string
	// OctopusDue asks for the common ancestor of all the recorded starts.
	OctopusDue bool
}

// ChooseResetTarget chooses the commit a reset moves to.
// A reset to start with no start to move to archives; every other target refuses a commit missing from the repository.
// The report-head target's commit comes from a report, so it gets an empty choice.
func ChooseResetTarget(f ResetTargetFacts) ResetTargetChoice {
	if f.To == resetToStart {
		switch {
		case len(f.Starts) == 0:
			return ResetTargetChoice{ArchiveReason: "no batch recorded a start commit"}
		case len(f.Missing) > 0:
			return ResetTargetChoice{ArchiveReason: fmt.Sprintf("recorded start commit(s) %s are not in this repository", strings.Join(f.Missing, ", "))}
		case f.OldestStart == "":
			return ResetTargetChoice{OctopusDue: true}
		}
		return ResetTargetChoice{SHA: f.OldestStart}
	}
	// A reset to pre-fix guards its own head alone, not the other recorded commits.
	missing := len(f.Missing) > 0
	if f.To == resetToPreFix {
		missing = !f.PreFixExists
	}
	if missing {
		return ResetTargetChoice{Refusal: refuseReset(f.To, resetMissingCommit, f.MissingClause)}
	}
	switch f.To {
	case resetToPreFix:
		return ResetTargetChoice{SHA: f.PreFixHead}
	case resetToBatchStart:
		return ResetTargetChoice{SHA: f.BatchStart}
	case resetToLastBatchHead:
		if f.LatestHead == "" {
			return ResetTargetChoice{Refusal: refuseReset(f.To, resetNoLatestHead, "the recorded batch heads share no single latest commit", resetToStartStep)}
		}
		return ResetTargetChoice{SHA: f.LatestHead}
	}
	return ResetTargetChoice{}
}

// ResetReach accepts the commit sha only when it is an ancestor of HEAD.
// Otherwise a reset to start archives without moving, and every other target is refused.
func ResetReach(to, sha, head string, reachable bool) ResetTargetChoice {
	if reachable {
		return ResetTargetChoice{SHA: sha}
	}
	reason := fmt.Sprintf("the recorded commit %s is not an ancestor of HEAD %s, so the branch was rewritten under the run", sha, head)
	if to == resetToStart {
		return ResetTargetChoice{ArchiveReason: reason}
	}
	return ResetTargetChoice{Refusal: refuseReset(to, resetNotAncestor, reason, resetToStartStep)}
}

// ReportHeadFacts is what was read of the report head a reset to report-head moves to.
type ReportHeadFacts struct {
	// Batch is the batch the reset names, and BatchStart its recorded start commit.
	Batch      int
	BatchStart string
	// ReportRead reports whether the batch's report parsed, and ReadError why it did not.
	ReportRead bool
	ReadError  string
	// Head is the report's resolved head commit, and HeadExists whether the repository has it.
	Head       string
	HeadExists bool
	// MissingClause names the head as absent and the way forward, for the refusal.
	MissingClause string
	// Descends reports whether Head is BatchStart or descends from it.
	Descends bool
}

// RefuseReportHead refuses a report head the branch cannot move to, and returns nil for one it can.
// It refuses an unreadable report, a head missing from the repository and a head not descending from the batch's start.
func RefuseReportHead(f ReportHeadFacts) *ResetRefusal {
	switch {
	case !f.ReportRead:
		return refuseReset(resetToReportHead, resetUnreadable, fmt.Sprintf("batch %d has no readable report (%s)", f.Batch, f.ReadError),
			fmt.Sprintf("wait for the fork's report, or run `lym webster recover-batch %02d`", f.Batch))
	case !f.HeadExists:
		return refuseReset(resetToReportHead, resetMissingCommit, f.MissingClause)
	case !f.Descends:
		return refuseReset(resetToReportHead, resetNotDescending,
			fmt.Sprintf("the report head %s does not descend from batch %d's start %s", f.Head, f.Batch, f.BatchStart), resetToStartStep)
	}
	return nil
}

// ForeignDirt refuses a reset to to that would discard a dirty tracked path the run did not write.
// rerun is the way-forward step that repeats the reset.
// It returns nil when every dirty path is one of own.
func ForeignDirt(to string, dirty, own []string, rerun string) *ResetRefusal {
	var foreign []string
	for _, p := range dirty {
		if !slices.Contains(own, p) {
			foreign = append(foreign, p)
		}
	}
	if len(foreign) == 0 {
		return nil
	}
	return refuseReset(to, resetForeignDirt, "tracked changes outside the run's own writes would be lost: "+strings.Join(foreign, ", "),
		"commit them on the task branch, or restore each with `git checkout -- <path>`", rerun)
}

// OwnWrite is one write the run's sessions recorded.
type OwnWrite struct {
	// Succeeded reports whether the write succeeded.
	Succeeded bool
	// Path is the written file's tracked worktree-relative slash path, empty when it has none.
	Path string
}

// OwnTrackedPaths returns the sorted tracked paths the run wrote successfully, each once, and nil when there is none.
// A failed write is not evidence: the paths are exempted from the dirt check by path, not content.
func OwnTrackedPaths(writes []OwnWrite) []string {
	var own []string
	for _, w := range writes {
		if w.Succeeded && w.Path != "" {
			own = append(own, w.Path)
		}
	}
	slices.Sort(own)
	return slices.Compact(own)
}
