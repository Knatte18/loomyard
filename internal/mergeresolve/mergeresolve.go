// mergeresolve.go implements Resolve, which merges a source into the current pair.
// The conflicts the merge leaves are resolved, or the merge is aborted.

package mergeresolve

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// maxConflictAttempts is the number of conflict-resolution sessions one merge spends before it reports stuck:
// one first attempt, one retry.
const maxConflictAttempts = 2

// Resolve merges source into the current pair.
// If the merge produces conflicts, it drives at most two conflict-resolution sessions to clear them.
// A conflict a session hands back aborts the merge with no further session.
// A resolver that refuses conflicts aborts the merge with no session.
// A non-empty tip is the commit merged in place of source's own tip;
// an empty tip merges source by name.
//
// A conflict counts as resolved only when no line of a conflicted file starts with a conflict marker,
// whatever the session reports, since a concluded merge cannot be undone.
func (r *Resolver) Resolve(ctx context.Context, source, tip string) (Result, error) {
	if err := entryErr(ctx); err != nil {
		return Result{}, err
	}

	// Crash recovery: the same Resolve call is made again verbatim after a crash,
	// and a half-resolved worktree left by a killed session is not a state to resume into.
	inProgress, err := r.deps.Fabric.MergeInProgress()
	if err != nil {
		return Result{}, fmt.Errorf("mergeresolve: check merge in progress: %w", err)
	}
	if inProgress {
		if _, err := r.deps.Fabric.MergeAbort(); err != nil {
			return Result{}, fmt.Errorf("mergeresolve: abort in-progress merge before a clean attempt: %w", err)
		}
	}

	// A report is one call's ephemeral diagnostics.
	// One left by an earlier call would get this call's first attempt refused, since its output file would already exist.
	if err := r.clearStaleReports(); err != nil {
		return Result{}, err
	}

	var mergeRes fabriclayout.MergeResult
	if tip == "" {
		mergeRes, err = r.deps.Fabric.MergeIn(source)
	} else {
		mergeRes, err = r.deps.Fabric.MergeInAt(source, tip)
	}
	if err != nil {
		return r.mergeInErrorResult(ctx, err)
	}

	if mergeRes.AlreadyUpToDate {
		return Result{Outcome: OutcomeResolved, AlreadyUpToDate: true}, nil
	}
	if len(mergeRes.Conflicts) == 0 {
		// The merge concluded itself: nothing further to do.
		return Result{Outcome: OutcomeResolved}, nil
	}

	if r.deps.RefuseConflicts {
		return r.abortAndStuck(ctx, fmt.Sprintf("the merge-in conflicts in %s and was aborted, since this merge takes no conflict resolution; way forward: send the run back to merge the parent branch, resolving the conflicts, then resume it", strings.Join(mergeRes.Conflicts, ", ")))
	}
	return r.resolveConflicts(ctx, mergeRes.Conflicts)
}

// mergeInErrorResult returns a stuck verdict for a merge-in error, with its own reason text for a foreign merge state.
// The merge must not be aborted here: a foreign merge state is real state a human left behind and is never touched,
// and every other case is a refusal made before anything was mutated, so there is nothing to unwind.
func (r *Resolver) mergeInErrorResult(ctx context.Context, mergeErr error) (Result, error) {
	var foreign *fabricengine.ErrForeignMergeState
	switch {
	case errors.As(mergeErr, &foreign):
		return r.stuck(ctx, fmt.Sprintf("merge-in refused: foreign merge state left behind by a human: %s", mergeErr))
	default:
		return r.stuck(ctx, fmt.Sprintf("merge-in failed: %s", mergeErr))
	}
}

// resolveConflicts runs at most a fixed number of conflict-resolution sessions over conflicts
// and returns the merge's verdict.
// A session's own claim of success is not trusted: the content of the conflicted files is verified.
// A conflict the session hands back is trusted: the merge is aborted with no further session.
func (r *Resolver) resolveConflicts(ctx context.Context, conflicts []string) (Result, error) {
	for attempt := 1; attempt <= maxConflictAttempts; attempt++ {
		spec, err := buildConflictSpec(r.deps, conflicts, attempt)
		if err != nil {
			return Result{}, fmt.Errorf("mergeresolve: build conflict spec for attempt %d: %w", attempt, err)
		}

		runResult, err := r.deps.Shuttle.Run(spec)
		if err != nil {
			if cerr := cancelErr(ctx); cerr != nil {
				return Result{}, cerr
			}
			return Result{}, fmt.Errorf("mergeresolve: conflict session run (attempt %d): %w", attempt, err)
		}

		if runResult.Outcome != shuttleengine.OutcomeDone {
			// An outcome this package does not recognize is treated like died or timeout: none may conclude the merge.
			// The warning is logged before the abort, so the diagnostic survives even when MergeAbort itself fails.
			logger.Warn("mergeresolve: non-done conflict session outcome", "outcome", runResult.Outcome, "attempt", attempt, "sessionID", runResult.SessionID, "runDir", runResult.RunDir)
			return r.abortAndStuck(ctx, fmt.Sprintf("conflict session outcome %q (attempt %d)", runResult.Outcome, attempt))
		}

		reportPath := spec.OutputFiles[0]
		openConflict, handedBack, err := readOpenConflict(reportPath)
		if err != nil {
			return Result{}, fmt.Errorf("mergeresolve: conflict session report (attempt %d): %w", attempt, err)
		}
		if handedBack {
			if openConflict == "" {
				openConflict = "the session named neither side's wish"
			}
			res, err := r.abortAndStuck(ctx, fmt.Sprintf("the conflict session handed back a conflict that needs a decision: %s; report: %s", openConflict, reportPath))
			res.HandedBack = err == nil
			return res, err
		}

		unresolved, err := scanUnresolved(r.deps.WorktreeRoot, conflicts)
		if err != nil {
			return Result{}, fmt.Errorf("mergeresolve: scan conflict resolution (attempt %d): %w", attempt, err)
		}

		if len(unresolved) == 0 {
			return r.concludeResolved(ctx, conflicts, attempt)
		}

		if attempt == maxConflictAttempts {
			return r.abortAndStuck(ctx, fmt.Sprintf("conflict markers still present after %d attempt(s) in: %s", attempt, strings.Join(unresolved, ", ")))
		}
		// The retry takes a fresh attempt number, so its report path differs from this attempt's
		// and the retry is not refused for an output file that already exists.
	}

	// Unreachable: the final attempt always returns from inside the loop.
	return Result{}, fmt.Errorf("mergeresolve: resolveConflicts: exhausted attempts without a terminal result")
}

// concludeResolved stages and concludes the merge whose conflicts the session numbered attempt resolved.
// Untracked files in the worktree abort the merge instead.
func (r *Resolver) concludeResolved(ctx context.Context, conflicts []string, attempt int) (Result, error) {
	// A new file is never part of a merge commit.
	// Untracked files the session left therefore halt the merge before anything is staged.
	untracked, err := r.deps.Fabric.MergeUntrackedFiles()
	if err != nil {
		return Result{}, fmt.Errorf("mergeresolve: list untracked files (attempt %d): %w", attempt, err)
	}
	if len(untracked) > 0 {
		return r.abortAndStuck(ctx, fmt.Sprintf("conflict session left untracked file(s) (attempt %d): %s", attempt, strings.Join(untracked, ", ")))
	}

	// The order of the calls below matters: it is the reason the staging verbs are separate.
	if _, err := r.deps.Fabric.MergeStageResolved(conflicts); err != nil {
		return Result{}, fmt.Errorf("mergeresolve: stage resolved conflict paths (attempt %d): %w", attempt, err)
	}
	if _, err := r.deps.Fabric.MergeStageTracked(); err != nil {
		return Result{}, fmt.Errorf("mergeresolve: stage tracked edits (attempt %d): %w", attempt, err)
	}
	if _, err := r.deps.Fabric.MergeContinue(""); err != nil {
		return Result{}, fmt.Errorf("mergeresolve: conclude resolved merge (attempt %d): %w", attempt, err)
	}
	return Result{Outcome: OutcomeResolved}, nil
}

// clearStaleReports removes every resolution report an earlier call left in the scratch directory.
// An absent scratch directory has nothing to clear.
func (r *Resolver) clearStaleReports() error {
	entries, err := os.ReadDir(r.deps.ScratchDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("mergeresolve: list scratch directory %s: %w", r.deps.ScratchDir, err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, reportNamePrefix) || !strings.HasSuffix(name, ".md") {
			continue
		}
		if err := os.Remove(filepath.Join(r.deps.ScratchDir, name)); err != nil {
			return fmt.Errorf("mergeresolve: remove stale report %s: %w", name, err)
		}
	}
	return nil
}

// stuck returns the context-cancellation error if ctx was cancelled, and otherwise a stuck Result carrying reason.
// A stuck verdict returned under a cancelled context would look like a genuine verdict,
// so no stuck verdict may be returned without this check.
func (r *Resolver) stuck(ctx context.Context, reason string) (Result, error) {
	if err := cancelErr(ctx); err != nil {
		return Result{}, err
	}
	return Result{Outcome: OutcomeStuck, Reason: reason}, nil
}

// abortAndStuck aborts the in-progress merge unconditionally, then reports reason as a stuck verdict.
// If ctx was cancelled, the context-cancellation error is returned in its place.
func (r *Resolver) abortAndStuck(ctx context.Context, reason string) (Result, error) {
	if _, err := r.deps.Fabric.MergeAbort(); err != nil {
		return Result{}, fmt.Errorf("mergeresolve: abort merge after %s: %w", reason, err)
	}
	return r.stuck(ctx, reason)
}
