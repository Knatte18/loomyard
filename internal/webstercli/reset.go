// reset.go implements the `reset` webster verb:
// the guarded way to move the task branch back to a commit the run recorded.
// It plans the reset with websterengine.PlanReset and performs it through fabricengine's pair-checkout reset.
// In standalone mode it performs it through gitrepo's keep-reset instead.
// Inside a tent it asks the broker for a host run, which ResetForTent performs on the pair's own branch.
// It then clears the persisted pre-fix head and fabric-syncs state.json.
// That records commit marks the run's transition at the new tip.
// The verb pushes it before it returns, even when the sync fails after the commit landed.
// A reset to start ends by archiving the run record, or archives alone when the start cannot be moved to.
// The verb runs no git of its own, so an agent that is denied `git reset --hard` still has a way to recover.
package webstercli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/preflight"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/tenting"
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
			target := websterengine.ResetTarget(to)
			// A tented session cannot write the code store, so the host runs its reset.
			// The test comes before any webster lock, which the host run takes itself.
			if tenting.InCodeStore(c.geom.WorktreeRoot) {
				return c.resetTented(cmd, target, batch)
			}
			return c.reset(cmd, target, batch)
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "the recorded commit to reset to: start, pre-fix, report-head, last-batch-head or batch-start (required); report-head and batch-start take --batch")
	cmd.Flags().IntVar(&batch, "batch", 0, "the batch number report-head and batch-start resolve against (refused for the other targets)")
	return cmd
}

// reset runs the reset to target in this process and prints its envelope on cmd's output.
// With hostReset set, it moves the pair's own branch for a confined session:
// every git read of the worktree runs confined, and no file that session writes is opened through a link.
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

	// The lease is taken before the host git opens, since that git's start may hold the lease's holder frozen.
	acquireLease := websterengine.AcquireStateMutation
	if c.hostReset != nil {
		acquireLease = websterengine.AcquireStateMutationNoFollow
	}
	mutateLock, err := acquireLease(c.geom.ScratchDir)
	if err != nil {
		return fail(err.Error())
	}
	mutateHeld := true
	defer func() {
		if mutateHeld {
			_ = mutateLock.Release()
		}
	}()

	var host *fabricengine.HostGit
	var own fabricengine.OwnBranch
	openFabric := c.openFabric
	if c.hostReset != nil {
		if own, err = fabricengine.HostHeadOnOwn(c.hostReset); err != nil {
			return fail(err.Error())
		}
		if host, err = fabricengine.OpenHostGit(c.hostReset); err != nil {
			return fail(err.Error())
		}
		defer func() {
			if err := host.Close(); err != nil {
				logger.Warn("webstercli: the host git of the reset was not closed", "error", err)
			}
		}()
		// The records worktree is named directly, so no link in the code worktree leads to the run's files.
		recordsAnchor := filepath.Join(fabricengine.RecordsWorktree(c.hostReset), c.hostReset.AnchorRel)
		c.geom.WebsterDir = websterengine.Dir(recordsAnchor)
		c.geom.ReportsDir = websterengine.ReportsDir(recordsAnchor)
		c.geom.Git = websterengine.NewWrappedGit(host.Runner())
		c.geom.NoFollow = true
		openFabric = func() (*fabricengine.Fabric, error) {
			f, err := c.openFabric()
			if err != nil {
				return nil, err
			}
			if err := f.UseHostRecords(host, own); err != nil {
				return nil, err
			}
			return f, nil
		}
	}

	st, err := c.loadResetState()
	if err != nil {
		return fail(err.Error())
	}

	var fab *fabricengine.Fabric
	branch := standaloneBranch
	parentBranch := c.parentBranch
	mode := webstercore.ChooseResetMode(webstercore.ResetModeFacts{HostReset: c.hostReset != nil, FabricOpener: openFabric != nil})
	switch mode {
	case webstercore.ResetModeHost:
		// The branch comes from the pair's slug, so it is never the parent's.
		branch = func() (string, error) { return own.Name, nil }
		parentBranch = nil
	case webstercore.ResetModeFabric:
		if fab, err = openFabric(); err != nil {
			return fail(err.Error())
		}
		branch = fab.CurrentBranch
	}
	plan, err := websterengine.PlanReset(websterengine.ResetDeps{
		Geom:         c.geom,
		State:        st,
		Engines:      c.engines,
		Reed:         c.reed,
		ParentBranch: parentBranch,
		Branch:       branch,
		Standalone:   openFabric == nil,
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
		case webstercore.ResetModeHost:
			moveErr = fabricengine.HostResetOwnBranch(c.hostReset, rec, host, own, plan.SHA)
			if hook := hostResetMovedHook.Load(); moveErr == nil && hook != nil {
				(*hook)()
			}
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
		if err := c.saveResetState(st); err != nil {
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
	committed, syncErr := fabricSync(openFabric, c.anchorRel, c.syncOptions, "reset", transition...)
	// The push below waits without bound for a push of the pair, whose holder the host git's start may hold frozen.
	if host != nil {
		if err := host.Runner().Suspend(); err != nil {
			logger.Warn("webstercli: the host git of the reset was not suspended", "error", err)
		}
	}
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
	if target == websterengine.ResetToStart || openFabric == nil {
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

// loadResetState loads state.json for the reset, following no link to it when the geometry says so.
func (c *websterCLI) loadResetState() (*websterengine.State, error) {
	if c.geom.NoFollow {
		return websterengine.LoadStateNoFollow(c.geom.WebsterDir)
	}
	return websterengine.LoadState(c.geom.WebsterDir, c.geom.ScratchDir)
}

// saveResetState saves st, as loadResetState loads it.
func (c *websterCLI) saveResetState(st *websterengine.State) error {
	if c.geom.NoFollow {
		return websterengine.SaveStateNoFollow(c.geom.WebsterDir, st)
	}
	return websterengine.SaveState(c.geom.WebsterDir, c.geom.ScratchDir, st)
}

// resetTented runs the reset of a tented session on the host through the broker.
// It prints the host's envelope as its own.
// Only the report-head target, which Master runs inside its run, is run so; every other target is refused.
// It reads and writes no webster state.
func (c *websterCLI) resetTented(cmd *cobra.Command, target websterengine.ResetTarget, batch int) error {
	out := cmd.OutOrStdout()
	fail := func(msg string) error {
		clihelp.SetExit(cmd.Context(), output.Err(out, msg))
		return nil
	}

	brokered := c.runner != nil && c.runner.Brokered()
	if refusal := webstercore.TentedResetRefusal(string(target), string(websterengine.ResetToReportHead), brokered); refusal != "" {
		return fail(refusal)
	}
	result, err := c.runner.RunKindWith(string(strandbroker.KindWebsterReset), c.worktreeName, shuttleengine.GatedArgs{Batch: batch})
	if err != nil {
		return fail(err.Error())
	}
	if len(result.Answer) == 0 {
		if result.Error != "" {
			return fail(result.Error)
		}
		return fail("webster: the host run of the reset recorded no answer; way forward: the operator runs `lym webster reset --to report-head` from a host shell")
	}
	var envelope map[string]any
	if err := json.Unmarshal(result.Answer, &envelope); err != nil {
		return fail(fmt.Sprintf("webster: the recorded answer of the host's reset is unreadable: %v; way forward: the operator runs `lym webster reset --to report-head` from a host shell", err))
	}
	succeeded, _ := envelope["ok"].(bool)
	message, _ := envelope["error"].(string)
	delete(envelope, "ok")
	delete(envelope, "error")
	if succeeded {
		clihelp.SetExit(cmd.Context(), output.Ok(out, envelope))
		return nil
	}
	clihelp.SetExit(cmd.Context(), output.ErrFields(out, message, envelope))
	return nil
}

// hostResetMovedHook is a test seam, nil in production, called once a host run's reset has moved the branch.
var hostResetMovedHook atomic.Pointer[func()]

// ResetForTent runs the report-head reset of batch in the hub worktree at location for a confined session.
// The host runs it on that session's behalf.
// It answers the verb's envelope.
// A reset that failed also answers an error carrying the envelope's message.
func ResetForTent(location *lymcwd.Location, batch int) (json.RawMessage, error) {
	c := &websterCLI{}
	if err := c.wire(location, preflight.ModeHub, location.AnchorPath(), "", "", ""); err != nil {
		return nil, err
	}
	c.hostReset = location
	c.engines = websterengine.NoFollowEngines(c.engines)
	c.pushRecords = pushHostResetRecords(location, c.runID)

	verb := &cobra.Command{
		Use:  "reset",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.reset(cmd, websterengine.ResetToReportHead, batch)
		},
	}
	var out bytes.Buffer
	code := clihelp.Execute(verb, &out, []string{})
	envelope := json.RawMessage(bytes.TrimSpace(out.Bytes()))
	if code == 0 {
		return envelope, nil
	}
	var failed struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(envelope, &failed); err != nil || failed.Error == "" {
		return envelope, fmt.Errorf("webster: the reset run on the host failed: %s", envelope)
	}
	return envelope, errors.New(failed.Error)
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
		return pushRecordsOfRun(loc, runID, pairteardown.RunPush{BackoffSleep: sleep})
	}
}

// pushHostResetRecords returns the push of the records of the pair at loc for a reset run on the host.
// It sends the records branch of the pair's own branch alone, whatever either worktree's HEAD names.
func pushHostResetRecords(loc *lymcwd.Location, runID string) func() error {
	return func() error {
		cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(loc))
		if err != nil {
			return err
		}
		own, err := fabricengine.NewTopology(cfg).PairOwnBranch(loc, loc.WorktreeName)
		if err != nil {
			return err
		}
		return pushRecordsOfRun(loc, runID, pairteardown.RunPush{RecordsBranch: fabriclayout.RecordsBranchName(own.Name)})
	}
}

// pushRecordsOfRun runs push of the pair at loc for the run runID, from inside that pair.
// It waits without bound for a push of the pair already running.
func pushRecordsOfRun(loc *lymcwd.Location, runID string, push pairteardown.RunPush) error {
	name, err := fabricengine.PrimeName(loc)
	if err != nil {
		return err
	}
	prime, err := lymcwd.NamedWorktree(loc.HubPath, name)
	if err != nil {
		return err
	}
	push.LockWait = fabriclayout.LockWaitUnbounded
	push.TeardownWait = fabriclayout.StatusPushLockWait
	push.InsidePair = true
	_, err = pairteardown.PushRun(prime, loc, runID, push)
	return err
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
