// mergelifecycle.go implements the merge lifecycle verbs MergeContinue, MergeAbort and MergeInProgress.
// It also holds the run of every lifecycle verb's flow.
// The reads of a conclude's adoption and the list of the paths still conflicted are here too.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// runLifecycle runs the flow of a lifecycle verb, recording into rec.
// It returns the snapshot the flow ended on and what the verb returns.
// msg is the message a continue was told, and paths the ones a staging call names.
// The outcome is zero when the flow itself failed, and holds the still-conflicted list beside a refusal.
func (f *Fabric) runLifecycle(rec *Mutations, verb, msg string, paths []string) (fabriccore.Snapshot, fabriccore.MergeOutcome, error) {
	rules := map[string]fabriccore.Rule{
		fabriccore.MergeVerbContinue:      fabriccore.MergeContinueRule,
		fabriccore.MergeVerbAbort:         fabriccore.MergeAbortRule,
		fabriccore.MergeVerbStageResolved: fabriccore.MergeStageResolvedRule,
		fabriccore.MergeVerbStageTracked:  fabriccore.MergeStageTrackedRule,
	}
	rule, known := rules[verb]
	if !known {
		return fabriccore.Snapshot{}, fabriccore.MergeOutcome{}, fmt.Errorf("fabricengine: %q is no merge lifecycle verb", verb)
	}
	run := &mergeRun{f: f, rec: rec}
	run.facts = fabriccore.MergeFacts{Verb: verb, Message: msg, Paths: paths, Separator: os.PathSeparator}

	snapshot, err := runRule(rule, rule(fabriccore.Snapshot{Merge: run.facts}), run.read, run.lock, keepingLastError(&run.last, run.runners()), nil)
	// A flow that read nothing leaves the snapshot without the verb its verdict is picked by.
	snapshot.Merge = run.facts
	if err != nil {
		return snapshot, fabriccore.MergeOutcome{}, err
	}
	if n := len(snapshot.Outcomes); n > 0 && snapshot.Outcomes[n-1].Class != fabriccore.OutcomeDone {
		return snapshot, fabriccore.MergeOutcome{}, run.last
	}

	verdict := fabriccore.MergeVerdict(snapshot)
	switch verdict.Stop {
	case fabriccore.MergeStopForeign:
		err = &ErrForeignMergeState{}
	case fabriccore.MergeStopNoMerge:
		err = &ErrNoMergeInProgress{}
	case fabriccore.MergeStopGuard:
		err = newMergeGuardError(verdict.Reasons)
	case fabriccore.MergeStopNotConflicted:
		err = fmt.Errorf("fabricengine: %s", fabriccore.NotConflictedText(verdict.Path))
	}
	return snapshot, verdict, err
}

// readConcludeAnswer reads from repo the one answer that a conclude check asked for, into facts.
func readConcludeAnswer(repo *gitrepo.Repo, ask fabriccore.MergeAsk, facts *fabriccore.ConcludeSideFacts) error {
	switch ask {
	case fabriccore.MergeAskHead:
		head, err := repo.CurrentSHA()
		if err != nil {
			return fmt.Errorf("fabricengine: resolve HEAD to classify conclude state: %w", err)
		}
		facts.Head = head
	case fabriccore.MergeAskMergeHeadExists:
		present, err := repo.MergeHeadPresent()
		if err != nil {
			return fmt.Errorf("fabricengine: check merge head to classify conclude state: %w", err)
		}
		facts.MergeHeadPresent = &present
	case fabriccore.MergeAskHeadParents:
		parents, err := repo.CommitParents(facts.Head)
		if err != nil {
			return fmt.Errorf("fabricengine: read commit parents to classify conclude state: %w", err)
		}
		facts.HeadParentsRead, facts.HeadParents = true, parents
	default:
		return fmt.Errorf("fabricengine: classify conclude state: unknown read %q", ask)
	}
	return nil
}

// unifiedRemainingConflicts maps the paths still unmerged on each side onto one worktree-relative list,
// so the unresolved-conflicts refusal can name them instead of only asserting that some exist.
// Without the list, that refusal gives the operator nothing to act on.
// A merge is already in progress, so merge-in cannot reprint the paths.
// For a weft-side conflict, the remaining path sits behind the junction and plain `git status` does not reach it.
//
// The lookup is best-effort and never turns a precondition failure into a different error.
// A geometry read that fails is logged and yields no paths.
// The caller is already returning the refusal that matters.
// An I/O error from this read would hide the actual precondition.
// An unmappable path yields no list at all.
// A partial list would silently omit a path the operator must still resolve.
func (f *Fabric) unifiedRemainingConflicts(warpConflicts, weftConflicts []string) []string {
	l, err := lymcwd.ResolveWorktree(f.warpPath)
	if err != nil {
		logger.Warn("fabricengine: resolve layout to list remaining conflicts failed", "path", f.warpPath, "error", err)
		return nil
	}
	anchorRel, wiredNames, err := resolveMergeGeometry(l)
	if err != nil {
		logger.Warn("fabricengine: resolve merge geometry to list remaining conflicts failed", "path", f.warpPath, "error", err)
		return nil
	}
	unified, unmappable := unifyConflictPaths(warpConflicts, weftConflicts, anchorRel, wiredNames)
	if unmappable {
		logger.Warn("fabricengine: remaining conflicts include an unmappable path; reporting none",
			"warp_conflicts", warpConflicts, "weft_conflicts", weftConflicts)
		return nil
	}
	return unified
}

// MergeContinue concludes an in-progress merge once every conflict has been resolved in the worktree.
// With no record and no foreign git merge state it returns *ErrNoMergeInProgress.
// With no record but foreign state present it returns *ErrForeignMergeState, leaving that state untouched.
// Unmerged entries remaining on either side refuse with a *MergeGuardError carrying the unresolved-conflicts reason,
// and the result then lists the paths still conflicted.
// A record whose attempt never reached both sides refuses with the attempt-incomplete reason.
// A side whose live git merge differs from the one the record describes refuses with the recorded-merge-gone reason.
// All three are aggregated into one error, so which precondition failed never discloses evaluation order.
// The combined write lock is acquired before the record is read and the guards run,
// so no concurrent lifecycle verb can retire or advance the record between the checks and the action.
// It lands the conclude commit with msg as the message override.
// It then records correspondence and deletes the merge-state record.
// A conclude that fails returns *ErrMergeIncomplete and keeps the record.
// It returns a MergeResult whose Committed and AlreadyUpToDate come from the record's own fields.
// Committed is true when the pair carries this merge's conclude-commit.
// It is false when both sides only fast-forwarded or never moved.
// AlreadyUpToDate is true when the attempt had recorded both sides already carrying the resolved source.
// A call that lost the race for the same merge and then crashed leaves such a record for this one to resume.
func (f *Fabric) MergeContinue(msg string) (res fabriclayout.MergeResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { finalizeMergeResult(&res, rec) }()

	_, outcome, err := f.runLifecycle(rec, fabriccore.MergeVerbContinue, msg, nil)
	if err != nil {
		return fabriclayout.MergeResult{Conflicts: outcome.Conflicts}, err
	}
	return fabriclayout.MergeResult{AlreadyUpToDate: outcome.AlreadyUpToDate, Committed: outcome.Committed}, nil
}

// MergeAbort discards an in-progress merge, restoring the warp side alone to its pre-merge SHA.
// The weft is not a merge participant, so this call leaves it alone.
// With no record and no foreign git merge state it returns *ErrNoMergeInProgress.
// With no record but foreign state present it returns *ErrForeignMergeState.
// An attempt whose conclude may already have landed refuses with a *MergeGuardError
// carrying the conclude-landed reason, before anything is reset.
// MergeContinue recovers that shape, and it is idempotent across a resumed run.
// The combined write lock is acquired before the record is read and that guard runs,
// so the guard sees a conclude that lands while this call waits, rather than the reset destroying it.
// The reset covers a side that fast-forwarded or never moved.
// It then deletes the merge-state record and returns a MergeResult with Committed false.
func (f *Fabric) MergeAbort() (res fabriclayout.MergeResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { finalizeMergeResult(&res, rec) }()

	_, _, err = f.runLifecycle(rec, fabriccore.MergeVerbAbort, "", nil)
	return fabriclayout.MergeResult{}, err
}

// MergeInProgress reports whether fabric has a merge in progress on this pair.
// It is a read-only probe: it returns no MutationRecord,
// and it answers from fabric's own merge record alone.
// It does not probe foreign plain-git merge state, which does not make a fabric merge in progress.
func (f *Fabric) MergeInProgress() (bool, error) {
	return f.mergeRecordExists()
}
