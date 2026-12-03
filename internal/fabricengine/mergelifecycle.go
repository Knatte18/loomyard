// mergelifecycle.go implements the merge lifecycle verbs MergeContinue, MergeAbort and MergeInProgress.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// runLifecycle runs the flow of a lifecycle verb, recording into rec.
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

	snapshot, err := run.run(rule, rule(fabriccore.Snapshot{Merge: run.facts}))
	// A flow that read nothing leaves the snapshot without the verb its verdict is picked by.
	snapshot.Merge = run.facts
	if err != nil {
		return snapshot, fabriccore.MergeOutcome{}, err
	}
	if failed, ok := fabriccore.LastFailure(snapshot); ok {
		return snapshot, fabriccore.MergeOutcome{}, failed.Err
	}

	verdict := fabriccore.MergeVerdict(snapshot)
	return snapshot, verdict, f.stopError(verdict, "")
}

// readConcludeAnswer reads from the checkout at dir the one answer that a conclude check asked for, into facts.
func readConcludeAnswer(reader *snapshotReader, dir string, ask fabriccore.MergeAsk, facts *fabriccore.ConcludeSideFacts) error {
	repo := reader.repo(dir)
	switch ask {
	case fabriccore.MergeAskHead:
		head, err := reader.headCommit(dir)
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
// so the unresolved-conflicts refusal can name them.
// A weft-side conflict sits behind the junction, where plain `git status` does not reach it.
//
// The lookup is best-effort: a failed geometry read is logged and yields no paths.
// An I/O error here would hide the precondition the caller is already refusing on.
// An unmappable path yields no list at all, since a partial list would silently omit a path the operator must resolve.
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
	unified, unmappable := fabriccore.UnifyConflictPaths(warpConflicts, weftConflicts, anchorRel, wiredNames, os.PathSeparator)
	if unmappable {
		logger.Warn("fabricengine: remaining conflicts include an unmappable path; reporting none",
			"warp_conflicts", warpConflicts, "weft_conflicts", weftConflicts)
		return nil
	}
	return unified
}

// MergeContinue concludes an in-progress merge once every conflict has been resolved in the worktree.
// With no record it returns *ErrNoMergeInProgress, or *ErrForeignMergeState when foreign state is present.
// Failed preconditions are refused with a *MergeGuardError;
// for unresolved conflicts the result lists the paths still conflicted.
// The combined write lock is acquired before the record is read and the guards run,
// so no concurrent lifecycle verb can retire or advance the record between the checks and the action.
// msg overrides the conclude commit's message.
// A conclude that fails returns *ErrMergeIncomplete and keeps the record.
// Committed is true when the pair carries this merge's conclude-commit, and false when both sides only fast-forwarded.
// AlreadyUpToDate is true when the record shows both sides already carrying the resolved source.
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
// With no record it returns *ErrNoMergeInProgress, or *ErrForeignMergeState when foreign state is present.
// An attempt whose conclude may already have landed refuses with a *MergeGuardError
// carrying the conclude-landed reason, before anything is reset.
// The combined write lock is acquired before the record is read,
// so the guard sees a conclude that lands while this call waits, rather than the reset destroying it.
func (f *Fabric) MergeAbort() (res fabriclayout.MergeResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { finalizeMergeResult(&res, rec) }()

	_, _, err = f.runLifecycle(rec, fabriccore.MergeVerbAbort, "", nil)
	return fabriclayout.MergeResult{}, err
}

// MergeInProgress reports whether fabric has a merge in progress on this pair.
// It answers from fabric's own merge record alone, not from foreign plain-git merge state.
func (f *Fabric) MergeInProgress() (bool, error) {
	return f.mergeRecordExists()
}
