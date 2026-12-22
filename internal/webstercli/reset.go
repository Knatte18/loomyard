// reset.go implements the `reset` webster verb:
// the guarded way to move the task branch back to a commit the run recorded.
// It plans the reset with websterengine.PlanReset and performs it through fabricengine's pair-checkout reset.
// In standalone mode it performs it through gitrepo's keep-reset instead.
// It then clears the persisted pre-fix head and fabric-syncs state.json.
// That records commit marks the run's transition at the new tip.
// The verb pushes it before it returns, even when the sync fails after the commit landed.
// A reset to start ends by archiving the run record, or archives alone when the start cannot be moved to.
// The verb runs no git of its own, so an agent that is denied `git reset --hard` still has a way to recover.
package webstercli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/webstercore"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/spf13/cobra"
)

// resetCmd builds the `reset` subcommand.
func (c *websterCLI) resetCmd() *cobra.Command {
	var to string
	var batch int
	cmd := &cobra.Command{
		Use:         "reset",
		Short:       "move the task branch back to a commit the run recorded",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `reset moves the task worktree's HEAD, index and tracked files back to a commit
the run recorded, so a recovery needs no git reset of its own. It discards
commits above the target and uncommitted changes to tracked paths the run
wrote, and moves the remote task branch back too; untracked files, the records
side and every other branch are left alone.

Reach for it when a refusal names it as the way forward, or to start a run
over from its start commit.

--to names the target, one of:

  start            the run's start commit; also removes the run's live
                   recovery strands and archives the run record, so the
                   next "lym webster run" starts a new run
  pre-fix          the HEAD the verify gate started its fixes from
  report-head      the head_sha of batch --batch's report
  last-batch-head  the last batch head the run recorded
  batch-start      batch --batch's recorded start commit; also clears that
                   batch's recovery count, recovery start and recorded
                   signature changes

--batch is required for report-head and batch-start and refused for the
others. reset takes no raw SHA and has no force flag; FABRIC_SKIP_PUSH=1
leaves the remote task branch alone. A refusal names its way forward.

The envelope carries target, sha, mutations and partial; --to start and a
standalone reset add uncommitted and warnings, and --to start adds moved.
The reset pushes the run's records before it returns, a refusal whose records
commit landed included. A push that fails is reported in push_error and
recorded as a failed push, which holds the run.

Example:
  lym webster reset --to start
  lym webster reset --to report-head --batch 3`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			return c.reset(cmd, websterengine.ResetTarget(to), batch)
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "the recorded commit to reset to: start, pre-fix, report-head, last-batch-head or batch-start (required); report-head and batch-start take --batch")
	cmd.Flags().IntVar(&batch, "batch", 0, "the batch number report-head and batch-start resolve against (refused for the other targets)")
	return cmd
}

// reset runs the reset to target and prints its envelope on cmd's output.
func (c *websterCLI) reset(cmd *cobra.Command, target websterengine.ResetTarget, batch int) error {
	out := cmd.OutOrStdout()
	fail := func(msg string) error {
		clihelp.SetExit(cmd.Context(), output.Err(out, msg))
		return nil
	}

	if !slices.Contains(websterengine.ResetTargets, target) {
		names := make([]string, len(websterengine.ResetTargets))
		for i, known := range websterengine.ResetTargets {
			names[i] = string(known)
		}
		return fail(fmt.Sprintf("webster: reset --to %q is not one of %s; way forward: re-run `lym webster reset --to start`, or name another target, adding --batch NN for %s or %s",
			target, strings.Join(names, ", "), websterengine.ResetToReportHead, websterengine.ResetToBatchStart))
	}

	mutateLock, err := websterengine.AcquireStateMutation(c.geom.ScratchDir)
	if err != nil {
		return fail(err.Error())
	}
	mutateHeld := true
	defer func() {
		if mutateHeld {
			_ = mutateLock.Release()
		}
	}()

	st, err := websterengine.LoadState(c.geom.WebsterDir, c.geom.ScratchDir)
	if err != nil {
		return fail(err.Error())
	}

	var fab *fabricengine.Fabric
	branch := standaloneBranch
	mode := webstercore.ChooseResetMode(webstercore.ResetModeFacts{FabricOpener: c.openFabric != nil})
	if mode == webstercore.ResetModeFabric {
		if fab, err = c.openFabric(); err != nil {
			return fail(err.Error())
		}
		branch = fab.CurrentBranch
	}
	plan, err := websterengine.PlanReset(websterengine.ResetDeps{
		Geom:         c.geom,
		State:        st,
		Engines:      c.engines,
		Reed:         c.reed,
		ParentBranch: c.parentBranch,
		Branch:       branch,
		Standalone:   c.openFabric == nil,
	}, target, batch)
	if err != nil {
		return fail(err.Error())
	}

	var parent string
	if !plan.ArchiveOnly && mode == webstercore.ResetModeFabric {
		if parent, err = c.parentBranch(); err != nil {
			return fail(fmt.Sprintf("webster: reset --to %s refused: the parent branch is unknown (%v); way forward: run `lym fabric reconcile` to repair the pair, then re-run `lym webster reset --to %s`; a session lym refuses the verb from reports status: FAILED and the orch runs it", target, err, target))
		}
	}
	if target == websterengine.ResetToStart {
		var removeErr *websterengine.RecoveryStrandRemoveError
		if errors.As(websterengine.RemoveRecoveryStrands(c.runner, st), &removeErr) {
			return fail(fmt.Sprintf("webster: reset --to %s refused: %v; way forward: run `lym reed remove %s`, then re-run `lym webster reset --to %s`", target, removeErr, removeErr.GUID, target))
		}
	}
	rec := fabricengine.NewMutations("")
	if !plan.ArchiveOnly {
		var moveErr error
		switch mode {
		case webstercore.ResetModeFabric:
			moveErr = fab.ResetPairCode(rec, plan.SHA, parent, plan.OwnPaths, c.syncOptions)
		case webstercore.ResetModeStandalone:
			if err := c.standaloneKeepReset(plan); err != nil {
				return fail(err.Error())
			}
		}
		if moveErr != nil {
			if remoteBranchMoved(rec) {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, fmt.Sprintf("webster: reset --to %s moved the remote task branch and did not finish: %v", target, moveErr), map[string]any{
					"mutations": rec.Entries(),
					"partial":   true,
				}))
				return nil
			}
			return fail(fmt.Sprintf("webster: reset --to %s refused: %v", target, moveErr))
		}

		st.PreFixHead = ""
		st.FixedHead = ""
		st.FixedBase = ""
		if target == websterengine.ResetToBatchStart {
			if bs := st.Batches[batch]; bs != nil {
				bs.Recoveries = 0
				bs.RecoveryStartSHA = ""
				// The reset drops the commits that built those signatures.
				bs.EarlierSignatureChanges = nil
				if bs.Digest != nil {
					bs.Digest.SignatureChanges = nil
				}
			}
		}
		if err := websterengine.SaveState(c.geom.WebsterDir, c.geom.ScratchDir, st); err != nil {
			return fail(fmt.Sprintf("webster: the branch was reset to %s but state.json could not be saved: %v; way forward: re-run `lym webster reset --to %s`", plan.SHA, err, target))
		}
	}

	warnings := []string{}
	if target == websterengine.ResetToStart {
		dropped, err := websterengine.ArchiveRunAfterReset(c.engines, c.geom, st)
		if err != nil {
			if plan.ArchiveOnly {
				return fail(err.Error())
			}
			return fail(fmt.Sprintf("webster: the branch was reset to %s but the run record was not archived: %v", plan.SHA, err))
		}
		warnings = append(warnings, dropped...)
	}
	_ = mutateLock.Release()
	mutateHeld = false

	// The run's last transition names the code tip a resume and a hand-over check against origin;
	// left naming a tip the reset dropped, it would refuse the resume and send the run back to that transition.
	var transition []fabriclayout.Trailer
	if c.runID != "" {
		transition = append(transition, fabriclayout.Trailer{Key: fabriclayout.TransitionTrailerKey, Value: c.runID})
	}
	committed, syncErr := fabricSync(c.openFabric, c.anchorRel, c.syncOptions, "reset", transition...)
	syncFacts := webstercore.ResetSyncFacts{SyncFailed: syncErr != nil, Committed: committed}
	var pushErr error
	// A records commit that landed is pushed, whether or not the sync failed after it.
	if syncErr == nil || committed {
		pushErr = c.pushResetRecords()
		switch {
		case errors.Is(pushErr, fabricengine.ErrHandedOver):
			syncFacts.Push = webstercore.ResetPushHandedOver
		case pushErr != nil:
			syncFacts.Push = webstercore.ResetPushFailed
		default:
			syncFacts.Push = webstercore.ResetPushed
		}
	}
	syncFailure := fmt.Sprintf("webster: the branch was reset but the fabric sync failed: %v; %s", syncErr, fabricSyncWayForward)
	answer := webstercore.AnswerResetSync(syncFacts)
	switch answer {
	case webstercore.ResetSyncRefuseUnpushed, webstercore.ResetSyncRefusePushed:
		return fail(syncFailure)
	case webstercore.ResetSyncRefuseHandedOver, webstercore.ResetSyncRefusePushFailed:
		msg := syncFailure
		// Nothing more is pushed for a handed-over run, so the sync's way forward would mislead.
		if answer == webstercore.ResetSyncRefuseHandedOver {
			msg = fmt.Sprintf("webster: the branch was reset, and the run was handed over: %v; the fabric sync also failed: %v; way forward: leave the run to that machine; a session reports status: FAILED to the orch", pushErr, syncErr)
		}
		clihelp.SetExit(cmd.Context(), output.ErrFields(out, msg, map[string]any{"push_error": pushErr.Error()}))
		return nil
	case webstercore.ResetSyncHandedOver:
		return fail(fmt.Sprintf("webster: the branch was reset, and the run was handed over: %v", pushErr))
	}

	fields := map[string]any{
		"target":    string(plan.Target),
		"mutations": rec.Entries(),
		"partial":   false,
	}
	if answer == webstercore.ResetSyncOKPushFailed {
		fields["push_error"] = pushErr.Error()
	}
	if !plan.ArchiveOnly {
		fields["sha"] = plan.SHA
	}
	// A standalone reset keeps every change git carries across, so it lists what it left whatever the target.
	if target == websterengine.ResetToStart || c.openFabric == nil {
		// The reset is done by now, so a failed listing is reported beside it rather than as a refusal.
		if uncommitted, err := websterengine.UncommittedPaths(c.geom); err != nil {
			warnings = append(warnings, fmt.Sprintf("the uncommitted paths could not be read: %v; `git status` in the task worktree lists them", err))
		} else {
			fields["uncommitted"] = append([]string{}, uncommitted...)
		}
		fields["warnings"] = warnings
	}
	if target == websterengine.ResetToStart {
		fields["moved"] = !plan.ArchiveOnly
		if plan.ArchiveOnly {
			fields["reason"] = plan.Reason
		}
	}
	clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
	return nil
}

// pushResetRecords pushes the run's records once and returns the push's failure.
// It returns nil when the push succeeded, or when the CLI's sync options or wiring skip it.
// It is synchronous, unlike the pusher's quiet retry, so an owed failure writes the record that holds the run.
// A failure other than a hand-over is logged as a warning.
func (c *websterCLI) pushResetRecords() error {
	if !webstercore.PushesRecords(c.pushRecords != nil, c.syncOptions.SkipGit, c.syncOptions.SkipPush) {
		return nil
	}
	err := c.pushRecords()
	if err != nil && !errors.Is(err, fabricengine.ErrHandedOver) {
		logger.Warn("webstercli: the reset's records push failed", "error", err)
	}
	return err
}

// pushPairRecords returns the synchronous push of the records of the pair at loc for the run runID.
// It waits for a push of the pair already running, since a push given up on a busy lock writes no record.
// A push that fails is recorded as a failed push of the run, an owed one included.
// sleep sleeps one delay of the push backoff; nil sleeps for real.
func pushPairRecords(loc *lymcwd.Location, runID string, sleep func(time.Duration)) func() error {
	return func() error {
		name, err := fabricengine.PrimeName(loc)
		if err != nil {
			return err
		}
		prime, err := lymcwd.NamedWorktree(loc.HubPath, name)
		if err != nil {
			return err
		}
		_, err = pairteardown.PushRun(prime, loc, runID, pairteardown.RunPush{
			BackoffSleep: sleep,
			LockWait:     fabriclayout.LockWaitUnbounded,
			TeardownWait: fabriclayout.StatusPushLockWait,
			InsidePair:   true,
		})
		return err
	}
}

// remoteBranchMoved reports whether rec holds a remote task branch update.
// Once that update is recorded, a failed reset is no longer a pre-flight refusal.
func remoteBranchMoved(rec *fabricengine.Mutations) bool {
	for _, entry := range rec.Entries() {
		if entry.Kind == fabriclayout.KindRemoteBranchUpdated {
			return true
		}
	}
	return false
}

// standaloneKeepReset performs the planned branch move in standalone mode with git's keep form, touching no remote.
// Keep carries every uncommitted change across and refuses, changing nothing, over one the move would overwrite;
// that refusal comes back as websterengine.KeepResetRefusal, naming each such path and its way forward.
func (c *websterCLI) standaloneKeepReset(plan websterengine.ResetPlan) error {
	repo := gitrepo.New(c.geom.WorktreeRoot)
	cause := repo.ResetKeep(plan.SHA)
	if cause == nil {
		return nil
	}
	var overwritten []string
	changed, changedErr := repo.WorktreeChangedFiles()
	moved, movedErr := repo.ChangedFilesSince(plan.SHA)
	if changedErr == nil && movedErr == nil {
		for _, path := range changed {
			if slices.Contains(moved, path) {
				overwritten = append(overwritten, path)
			}
		}
		slices.Sort(overwritten)
	}
	return websterengine.KeepResetRefusal(plan, cause, overwritten)
}

// standaloneBranch returns an empty branch name with no error.
// Standalone mode has no fabric handle to name the task branch.
// It also has no pair or recorded parent branch, so there is no foreign branch to refuse.
func standaloneBranch() (string, error) {
	return "", nil
}
