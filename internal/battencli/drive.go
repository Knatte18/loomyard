// drive.go holds the body of "lym batten run": batten's pre-run, then the shed driver over batten's seams.
// It also holds the driver lock, the run envelope the verb prints, and the exit codes of refused passes.

package battencli

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shedworktree"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/state"
)

// battenTacklerRecipe is the one-line description of a batten run the tackler's prompt names under its run heading.
const battenTacklerRecipe = "batten: a task worktree's whole lifecycle run from the hub's prime (create the pair, seed and run the task's own run, tear the pair down and land it). " +
	"A run whose Worktree-Create row never finished done has made no pair yet: " +
	"its absent task worktree and the absence of its records branch on origin are its fresh state, never a pair to restore or abandon."

// battenArbiterRecipe describes batten's rows and the arbiter's moves.
// The arbiter's prompt names it under its run heading.
const battenArbiterRecipe = "batten: a task worktree's whole lifecycle run from the hub's prime, in rows. " +
	"Worktree-Create claims the task and makes the pair, " +
	"so until it has finished done once, an absent task worktree and a records branch absent from origin are the fresh state, never a pair to restore; " +
	"Seed-Child writes the child's seed and run settings; " +
	"Open-Window, Seed-IDE and Open-IDE run the optional window and IDE commands; " +
	"Run-Shed watches the child's own run; " +
	"Close-Window runs the optional command that closes the task's window; " +
	"Land hands the child's friction notes on, pulls the prime, deploys and prunes the board; " +
	"Worktree-Teardown ends the session and removes the pair. " +
	"While the task worktree exists, the arbiter may make one fix of its own in it and commit it there; " +
	"otherwise, and after any fix, it re-launches, goes to the halted row or hands on."

// battenDriveRefusal is the refusal of a second batten driver for a run one already drives.
// A way-forward clause follows it.
const battenDriveRefusal = "battencli: a batten driver already drives this run"

// battenDriveLock names the driver lock "lym batten run" holds for its life.
// It also names the stale files removed once the lock is held, and what it says when another driver holds the lock.
// That refusal exits with the live-driver code, so a dobby never counts it as a failing pass.
func battenDriveLock(location *lymcwd.Location, slug string) sheddriver.DriveLock {
	return sheddriver.DriveLock{
		Path:        shedrun.DriverLock(location, slug),
		Stale:       []string{shedrun.ParkMarker(location, slug), shedrun.ResumeReport(location, slug)},
		Refusal:     battenDriveRefusal + fmt.Sprintf("; way forward: `lym batten status %s` shows the run, and the live batten driver settles it", slug),
		RefusalExit: dobbyengine.PassExitDriverLive,
		RetryClause: fmt.Sprintf("re-run lym batten run %s", slug),
	}
}

// driveRun is the run verb's body:
// batten's pre-run, then the shed driver over batten's seams under the driver lock, then the run envelope.
// An in-process pass watches for a cancel of its run while it drives.
func (c *battenCLI) driveRun(cmd *cobra.Command) error {
	if clihelp.ShouldAbort(cmd.Context()) {
		return nil
	}
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	if c.inProcess != nil {
		defer c.stopOnCancel(ctx)()
	}

	if err := c.battenPreRun(ctx); err != nil {
		output.Err(out, err.Error())
		clihelp.SetExit(ctx, passExitCode(err))
		return nil
	}

	exit := sheddriver.DriveVerb(out, battenDriveLock(c.location, c.slug), func(_ func() error) (map[string]any, error) {
		deps, err := c.driverDepsFor()
		if err != nil {
			return nil, err
		}
		exit, err := sheddriver.Run(ctx, deps)
		if err != nil {
			return nil, err
		}
		status, found, err := deps.ReadStatus()
		if err != nil {
			return nil, err
		}
		abandonedSession, _ := readAbandonedSession(c.env.ScratchDir)
		yieldReason, _ := readStuckReason(c.env.ScratchDir, battenrecipe.NameRunShed)
		return battenRunEnvelope(exit, status, found, abandonedSession, yieldReason, c.spec.RunBusyMessage)
	})
	clihelp.SetExit(ctx, exit)
	// A pass in process runs inside the dobby that drives the run, which is live while the pass runs.
	if c.inProcess != nil {
		return nil
	}
	// A hand pass leaves the run to its parent's dobby, so the dobby is made live once the pass is over.
	if err := c.ensureDobby(); err != nil {
		logger.Warn("battencli: the pass ended but its parent's dobby is not live", "slug", c.slug, "error", err.Error())
	}
	return nil
}

// passExitCode returns the exit code of a pass that refused with err before the step loop:
// the owned-elsewhere code for a run another machine owns; the covered code for a run a pause covers;
// the continue-refused code for a continue pass of a run dobby may not continue;
// the origin-wait code for a pass whose catch-up could not reach origin;
// the board-push-deferred code for a pass whose catch-up's board write a held board lock left unpushed;
// the refused-catch-up code for a pass whose catch-up failed otherwise or was refused;
// and 1 for any other refusal.
func passExitCode(err error) int {
	var owned *OwnedElsewhereError
	var covered *coveredRefusal
	var continueRefused *continueRefusal
	var catchUpRefused *catchUpRefusal
	switch {
	case errors.As(err, &owned):
		return dobbyengine.PassExitOwnedElsewhere
	case errors.As(err, &covered):
		return dobbyengine.PassExitCovered
	case errors.As(err, &continueRefused):
		return dobbyengine.PassExitContinueRefused
	case errors.As(err, &catchUpRefused) && errors.Is(err, dobbyengine.ErrOriginUnreachable):
		return dobbyengine.PassExitOriginWait
	case errors.As(err, &catchUpRefused) && errors.Is(err, boardengine.ErrPushDeferred):
		return dobbyengine.PassExitBoardPushDeferred
	case errors.As(err, &catchUpRefused):
		return dobbyengine.PassExitCatchUpRefused
	default:
		return 1
	}
}

// battenRunEnvelope builds the run verb's success envelope from how the driver ended and the status as it then reads.
// A run whose status is done, blocked, paused or awaiting reports outcome, halted_producer, reason and history_length.
// The envelope also reports abandonedSession when the teardown row recorded one.
// A busy exit returns busyMessage as the error, and a failed run the status's own error.
// A yield reports outcome yielded with the run still running,
// and it reports yieldReason, the hold or wait reason the run yielded on, as the reason.
func battenRunEnvelope(exit sheddriver.Exit, st shedengine.Status, found bool, abandonedSession, yieldReason, busyMessage string) (map[string]any, error) {
	if exit == sheddriver.ExitBusy || exit == sheddriver.ExitRunningElsewhere {
		return nil, errors.New(busyMessage)
	}
	if !found {
		return nil, errors.New("battencli: the run has no status file after the driver ended")
	}
	if exit == sheddriver.ExitYield {
		envelope := map[string]any{
			"outcome":         "yielded",
			"halted_producer": st.CurrentProducer,
			"reason":          yieldReason,
			"history_length":  len(st.History),
		}
		if abandonedSession != "" {
			envelope["abandonedSession"] = abandonedSession
		}
		return envelope, nil
	}
	switch st.State {
	case shedengine.StateFailed:
		return nil, errors.New(st.Error)
	case shedengine.StateDone, shedengine.StateBlocked, shedengine.StatePaused, shedengine.StateAwaiting:
	default:
		return nil, fmt.Errorf("battencli: the driver ended with the run's status at %q", st.State)
	}

	reason := ""
	if st.State == shedengine.StateBlocked || st.State == shedengine.StateAwaiting {
		reason = st.Error
	}
	envelope := map[string]any{
		"outcome":         string(st.State),
		"halted_producer": st.CurrentProducer,
		"reason":          reason,
		"history_length":  len(st.History),
	}
	if abandonedSession != "" {
		envelope["abandonedSession"] = abandonedSession
	}
	return envelope, nil
}

// readRunStatus reads batten's own status file.
func (c *battenCLI) readRunStatus() (shedengine.Status, bool, error) {
	return state.ReadJSON[shedengine.Status](c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
}

// reportSuffix returns four lowercase hex characters, the random part of a drive-reports file name.
// It keeps two same-second files apart, so a failed read, which leaves "0000", costs at most a rare name collision.
func reportSuffix() string {
	var b [2]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%04x", b)
}

// driverStep is the Go driver's step seam:
// the untilStop override when set, else the loop's waiter over the armed spec, labelled shedengine.CallerShed.
// It returns the envelope the waiter printed, or an error when it printed none.
// A step of an in-process pass that fails while a cancel of the run holds the cancel lock ends the pass's context,
// so the driver settles nothing and hands nothing back for a step the cancel ended.
func (c *battenCLI) driverStep(ctx context.Context, attempt string) ([]byte, error) {
	raw, err := c.runStep(ctx, attempt)
	if err != nil && c.inProcess != nil {
		c.endPassOnCancel()
	}
	return raw, err
}

// runStep runs one step of the Go driver: the untilStop override when set, else the loop's waiter.
func (c *battenCLI) runStep(ctx context.Context, attempt string) ([]byte, error) {
	if c.untilStop != nil {
		return c.untilStop(ctx, attempt)
	}
	var envelope bytes.Buffer
	shedverbs.RunUntilStop(ctx, c.spec, []string{"batten", "step", c.slug}, attempt, shedengine.CallerShed, &envelope)
	if envelope.Len() == 0 {
		return nil, errors.New("the step printed no envelope")
	}
	return envelope.Bytes(), nil
}

// driverGoto is the Go driver's goto seam: it moves the run onto target, labelled shedengine.CallerShed.
func (c *battenCLI) driverGoto(ctx context.Context, target string) error {
	_, err := shedverbs.RunGoto(ctx, c.spec, target, shedengine.CallerShed)
	return err
}

// battenHandBackNotice routes the notice of a hand-back at stop and reports whether it was posted.
// A paused stop sends nothing, since the operator asked for the pause.
// A Land or Worktree-Teardown stop that honoured a pause sends nothing either;
// its own reason names the goto that clears it.
// A stop at Land or Worktree-Teardown sends the row-stop notice with the stop's reason and the report at reportPath,
// and any other stop sends line.
// Both lines carry the stop's halt stamp, and a stop with a halt key of its own is noticed under that key.
func battenHandBackNotice(deps battenshed.RowNoticeDeps, slug, scratchDir string, stop sheddriver.Stop, line, reportPath string) bool {
	if stop.Key().State == string(shedengine.StatePaused) {
		return false
	}
	switch stop.CurrentProducer {
	case battenrecipe.NameLand, battenrecipe.NameWorktreeTeardown:
		if strings.HasPrefix(stop.Reason, battenshed.PauseHonouredPrefix) {
			return false
		}
		return battenshed.RowStopNotice(context.Background(), deps, slug, scratchDir, stop.CurrentProducer, stop.Reason, reportPath, stop.HistoryLength, stop.HaltKey, stop.HaltStamp)
	}
	return battenshed.HandBackNotice(context.Background(), deps, slug, scratchDir, stop.CurrentProducer, stop.HistoryLength, stop.HaltKey, line)
}

// driverDepsFor fills the shed driver's seams for batten's run in the prime.
// Every path comes from shedrun over the prime's location and the slug.
// Only fabric's push timing is read here, and nothing is built.
// The other configs, the model registry and the shuttle runner load when the `Tackler` or `Arbiter` seam is called.
// A seam left nil removes its rows from the driver's rule table.
// The stop report and the done step's envelope are written after the transition's own commit,
// so a hand-back's park and a done stop commit the run's records on the prime's pair.
func (c *battenCLI) driverDepsFor() (sheddriver.Deps, error) {
	location, slug := c.location, c.slug
	runID := shedrun.ResolveRunID(location, slug)
	pauseGeometry := func() (pauserecord.Geometry, error) { return hubgeom.PauseGeometry(location) }
	recordSettlement := func(record sheddriver.SettleRecord) {
		boardengine.RecordEvents(fabriclayout.BoardDir(location.HubPath), loomengine.SettlementEventDraft(slug, record))
	}
	var reportPath string
	fabricConfig, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(location))
	if err != nil {
		return sheddriver.Deps{}, err
	}
	timing, timingWarnings := fabricConfig.PushTiming()
	for _, warning := range timingWarnings {
		logger.Warn("battencli: " + warning)
	}

	return sheddriver.Deps{
		RunID:       runID,
		Step:        c.driverStep,
		Goto:        c.driverGoto,
		ReadStatus:  c.readRunStatus,
		RunLockHeld: func() (bool, error) { return runLockHeld(c.shedPaths.LockPath) },
		SaveEnvelope: func(raw []byte) (string, error) {
			path := filepath.Join(shedrun.DriveReportsDir(location, slug), sheddriver.EnvelopeFileName(time.Now(), reportSuffix()))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return "", err
			}
			return path, os.WriteFile(path, raw, 0o644)
		},
		SettlePath:         shedrun.SettleRecords(location, slug),
		RecordSettlement:   recordSettlement,
		NetworkWaitCeiling: timing.Ceiling,
		WaitRecordPath:     shedrun.DriveWaitRecord(location, slug),
		Pause: func(now time.Time) (pauserecord.Coverage, error) {
			geometry, err := pauseGeometry()
			if err != nil {
				return pauserecord.Coverage{}, err
			}
			return pauserecord.ReadCoverage(geometry.RecordPath, slug, now)
		},
		PauseHold: func(ctx context.Context) error {
			geometry, err := pauseGeometry()
			if err != nil {
				return err
			}
			return pauserecord.WaitUncovered(ctx, geometry.RecordPath, slug, pauserecord.Waiter{})
		},
		NewReportPath: func() string {
			reportPath = filepath.Join(shedrun.DriveReportsDir(location, slug), sheddriver.ReportFileName(time.Now(), reportSuffix()))
			return reportPath
		},
		HandBack: sheddriver.HandBackDeps{
			// The driver asks for the hand-back's report path just before it sends the hand-back's notices,
			// so `reportPath` is the report the notice names.
			Notify: func(stop sheddriver.Stop, line string) (bool, error) {
				return battenHandBackNotice(rowNotices(location, slug), slug, c.env.ScratchDir, stop, line, reportPath), nil
			},
			OrchRecorded: func() (bool, error) { return runParentRecorded(location, slug) },
			Park: func(reportPath string) error {
				// A failed commit leaves the records for the next one and still parks the run.
				if err := commitRunRecords(c.runRecordsDeps(), slug); err != nil {
					logger.Warn("battencli: committing the run records at the hand-back failed; the run is still parked", "slug", slug, "error", err)
				}
				marker := shedrun.ParkMarker(location, slug)
				if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
					return err
				}
				return os.WriteFile(marker, []byte(reportPath), 0o644)
			},
			Now: time.Now,
		},
		Tackler: func(stop sheddriver.Stop, reportPath string) (sheddriver.TacklerEnvelope, error) {
			deps, err := c.loadedTacklerDeps()
			if err != nil {
				return sheddriver.TacklerEnvelope{}, err
			}
			call, err := sheddriver.NewTacklerCall(deps, sheddriver.TacklerInput{RunID: runID, EnvelopePath: stop.EnvelopePath, ReportPath: reportPath, TraceCopy: stop.TraceCopy, StderrPath: stop.StderrPath})
			if err != nil {
				return sheddriver.TacklerEnvelope{}, err
			}
			return call.Settle()
		},
		ConsumeTackler: func(attemptDir string) error {
			return sheddriver.ConsumeTacklerAttempt(attemptDir, shedengine.RelaunchRequest{
				StatusPath:              c.shedPaths.StatusPath,
				LockPath:                c.shedPaths.LockPath,
				StatusLockPath:          c.shedPaths.StatusLockPath,
				Producers:               c.routing.Producers,
				RunID:                   runID,
				MissingStatusWayForward: c.shedPaths.MissingStatusWayForward,
			})
		},
		OpenAttempts: func(key sheddriver.StopKey) (string, string, bool, error) {
			tackler, applied, err := sheddriver.NewestTacklerAttempt(shedrun.TacklerDir(location, slug), key)
			if err != nil {
				return "", "", false, err
			}
			arbiters, err := loomengine.ListArbiterAttempts(shedrun.ArbiterDir(location, slug))
			if err != nil {
				return "", "", false, err
			}
			arbiter := ""
			for i := len(arbiters) - 1; i >= 0; i-- {
				if arbiters[i].StopKey == key {
					arbiter = arbiters[i].Dir
					break
				}
			}
			return tackler, arbiter, applied, nil
		},
		CommitRecords: func() error {
			return commitRunRecords(c.runRecordsDeps(), slug)
		},
		Arbiter:    c.arbiterSeam(runID),
		Now:        time.Now,
		StopRecord: sheddriver.StopRecordPaths{Path: shedrun.StopRecordFile(location, slug), LockPath: shedrun.StopRecordLock(location, slug)},
		// A landing halt names its kind on the status, and landingshed names which kinds a re-run can pass.
		TransientLandingHalt: landingshed.TransientHalt,
		RecordHalt: func(index int, row string, facts shedengine.HaltFacts) error {
			_, err := shedengine.RecordHaltFacts(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, index, row, facts)
			return err
		},
		// Worktree-Create's board claim is the one board push a batten row makes, and a refused one is synced before its re-step.
		BoardSync: func() error {
			skip := boardengine.ApplySkipEnv(boardengine.Config{})
			return boardengine.Sync(c.networkContext(), fabriclayout.BoardDir(location.HubPath), skip.SkipGit, skip.SkipPush)
		},
	}, nil
}

// runRecordsDeps returns the fabric calls that commit the run's records.
// It is the `recordsDeps` override when one is set, else the real calls over the prime's pair.
func (c *battenCLI) runRecordsDeps() commitStatusDeps {
	if c.recordsDeps != nil {
		return c.recordsDeps()
	}
	return battenCommitStatusDeps(c.location, c.slug, c.networkContext())
}

// arbiterSeam builds batten's arbiter seam, whose deps load on its first `Judge` call.
// A batten stop never awaits a review escalation, so `EscalationPending` answers false.
func (c *battenCLI) arbiterSeam(runID string) *sheddriver.ArbiterSeam {
	var loaded *shedarbiter.Deps
	seam := shedarbiter.Seam(shedarbiter.Deps{}, runID, func(string) bool { return false })
	seam.Judge = func(request sheddriver.ArbiterRequest) (sheddriver.ArbiterOutcome, error) {
		if loaded == nil {
			deps, err := c.loadedArbiterDeps()
			if err != nil {
				return sheddriver.ArbiterOutcome{}, err
			}
			loaded = &deps
		}
		deps, err := c.withTaskWorktree(*loaded)
		if err != nil {
			return sheddriver.ArbiterOutcome{}, err
		}
		return shedarbiter.Seam(deps, runID, func(string) bool { return false }).Judge(request)
	}
	return seam
}

// withTaskWorktree returns deps with the arbiter's worktree seam and prompt worktree over the task worktree.
// The prime's HEAD and tree move under other writers, so the arbiter never edits there.
// It is read on each call, since the task worktree appears at Worktree-Create and goes at Worktree-Teardown;
// while it is absent the call gets no seam and gives a verdict only.
func (c *battenCLI) withTaskWorktree(deps shedarbiter.Deps) (shedarbiter.Deps, error) {
	present, err := taskWorktreePresent(c.location, c.slug)
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	if !present {
		return deps, nil
	}
	taskLocation, err := taskWorktreeLocation(c.location, c.slug)
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	deps.Worktree = shedworktree.ArbiterSeam(taskLocation)
	deps.Prompt.Worktree = taskLocation.WorktreePath()
	return deps, nil
}

// tacklerDepsFor fills the tackler call's seams and fixed values over settings, shuttle and parentName.
// parentName is the run's parent orch.
// A batten tackler has no worktree snapshot, since the prime has other writers,
// and a resume names the halted row only.
func (c *battenCLI) tacklerDepsFor(settings sheddriver.TacklerSettings, shuttle sheddriver.AgentShuttle, parentName string) sheddriver.TacklerDeps {
	location, slug := c.location, c.slug
	settlePath := shedrun.SettleRecords(location, slug)
	return sheddriver.TacklerDeps{
		Closed: func(key sheddriver.StopKey, spawned time.Time) (bool, error) {
			records, err := sheddriver.ReadSettleRecords(settlePath)
			if err != nil {
				return false, err
			}
			for _, record := range records {
				if record.StopKey == key && record.Action == shedrun.SettleHandBack && record.At.After(spawned) {
					return true, nil
				}
			}
			return false, nil
		},
		ReadStatus: c.readRunStatus,
		Settings:   settings,
		TacklerDir: shedrun.TacklerDir(location, slug),
		AttemptDir: func(number int) string { return shedrun.TacklerAttemptDir(location, slug, number) },
		MarkerPath: shedrun.TacklerMarker(location, slug),
		Producers:  c.routing.Producers,
		PausedWithin: func(from, to time.Time) (time.Duration, error) {
			geometry, err := hubgeom.PauseGeometry(location)
			if err != nil {
				return 0, err
			}
			coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, slug, to)
			if err != nil {
				return 0, err
			}
			return pauserecord.Excluded(coverage.Intervals, from, to), nil
		},
		Recipe:         battenTacklerRecipe,
		GotoRoutedFrom: false,
		Prompt: sheddriver.TacklerPromptInput{
			Slug:       slug,
			ParentName: parentName,
			Worktree:   location.WorktreePath(),
			TraceDir:   logger.TraceDir(),
			DriverLog:  logger.TraceFile(),
		},
		StencilsDir: fabriclayout.StencilsDir(location.HubPath),
		Shuttle:     shuttle,
		Now:         time.Now,
	}
}

// loadedTacklerDeps loads the configs and the model registry and builds the prime's shuttle runner.
// It then fills the tackler call's seams over them.
func (c *battenCLI) loadedTacklerDeps() (sheddriver.TacklerDeps, error) {
	location := c.location
	dirs := fabricengine.ConfigDirs(location)
	shedConfig, err := sheddriver.LoadConfig(dirs)
	if err != nil {
		return sheddriver.TacklerDeps{}, err
	}
	battenConfig, err := battenshed.LoadConfig(dirs)
	if err != nil {
		return sheddriver.TacklerDeps{}, err
	}
	registry, err := modelspec.LoadRegistry(dirs)
	if err != nil {
		return sheddriver.TacklerDeps{}, err
	}
	settings, err := sheddriver.ResolveTackler(shedConfig, battenConfig.ShedOverride(), registry)
	if err != nil {
		return sheddriver.TacklerDeps{}, err
	}

	shuttle, err := c.primeShuttle(dirs)
	if err != nil {
		return sheddriver.TacklerDeps{}, err
	}
	return c.tacklerDepsFor(settings, shuttle, c.promptParentName()), nil
}

// promptParentName returns the run's parent orch name for the parent line of its tackler and arbiter prompts.
// A failed read answers "" with a warning: the line is optional, and the stop is still judged without it.
func (c *battenCLI) promptParentName() string {
	name, err := hubgeom.ParentOrchName(c.location, c.slug)
	if err != nil {
		logger.Warn("battencli: read the run's parent orch failed; its prompts name no parent", "slug", c.slug, "error", err)
		return ""
	}
	return name
}

// primeShuttle builds the prime's shuttle runner, shared by the tackler and the arbiter.
// The runner is built from the prime's own reed geometry,
// so an agent's strand lives in the prime's reed session and the task worktree's session shutdown never ends it.
func (c *battenCLI) primeShuttle(dirs configengine.Dirs) (sheddriver.AgentShuttle, error) {
	location := c.location
	access, err := primeAccess(location, dirs)
	if err != nil {
		return nil, err
	}
	pauseGeometry, err := hubgeom.PauseGeometry(location)
	if err != nil {
		return nil, err
	}
	runner := access.Runner
	runner.SetPause(pauseGeometry)
	runner.SetNotifier(func(line string) error {
		_, err := notifyRunParent(location, c.slug, line)
		return err
	})
	runner.SetReplyProbe(creelcli.AwaitsReplyProbe(location, battenProgram))
	// The tackler and the arbiter work for the task's run,
	// so their sessions count toward the task worktree's usage records.
	// Before Worktree-Create has made the pair there is no task worktree to record them in, which is no failure.
	present, err := taskWorktreePresent(location, c.slug)
	if err == nil && present {
		var taskLocation *lymcwd.Location
		taskLocation, err = taskWorktreeLocation(location, c.slug)
		if err == nil {
			shedadapters.TrackSessionUsage(runner, taskLocation, hubgeom.UsageHistoryPath(taskLocation), shuttleengines.RecordReaders(dirs))
		}
	}
	if err != nil {
		logger.Warn("battencli: locate the task worktree to record its tackler and arbiter sessions failed; they stay unrecorded", "slug", c.slug, "error", err)
	}
	return sheddriver.RunnerShuttle{Runner: runner}, nil
}

// loadedArbiterDeps returns the dependencies of the arbiter call, built from the config directories.
// The arbiter's settings come from shed.yaml, with the override in batten.yaml applied.
func (c *battenCLI) loadedArbiterDeps() (shedarbiter.Deps, error) {
	location, slug := c.location, c.slug
	dirs := fabricengine.ConfigDirs(location)
	shedConfig, err := sheddriver.LoadConfig(dirs)
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	battenConfig, err := battenshed.LoadConfig(dirs)
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	registry, err := modelspec.LoadRegistry(dirs)
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	settings, err := sheddriver.ResolveArbiter(shedConfig, battenConfig.ShedOverride(), registry)
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	shuttle, err := c.primeShuttle(dirs)
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	return shedarbiter.Deps{
		ReadStatus: c.readRunStatus,
		Settings:   settings,
		ArbiterDir: shedrun.ArbiterDir(location, slug),
		AttemptDir: func(number int) string { return shedrun.ArbiterAttemptDir(location, slug, number) },
		MarkerPath: shedrun.ArbiterMarker(location, slug),
		Producers:  c.routing.Producers,
		GotoGuard:  c.haltedRowGuard(),
		Stop:       arbiterstop.NewBattenReaders(),
		Prompt: shedarbiter.PromptInput{
			Recipe:     battenArbiterRecipe,
			ParentName: c.promptParentName(),
			Slug:       slug,
			Worktree:   location.WorktreePath(),
		},
		StencilsDir:        fabriclayout.StencilsDir(location.HubPath),
		AmendmentTarget:    func() string { return "" },
		Shuttle:            shuttle,
		Now:                time.Now,
		RelaunchRunID:      shedrun.ResolveRunID(location, slug),
		HandBackWayForward: arbiterstop.BattenHandBackWayForward,
	}, nil
}

// haltedRowGuard returns the arbiter's goto guard, which admits only the row the run is halted at.
// The guard reads the halted row from the status on each call.
// A goto to an earlier row would re-run Seed-Child over a live pair's local config layer and seed, or Worktree-Create.
// The batten recipe has no PR-Review row, so no batten goto or relaunch moves a run onto that row:
// the goto and relaunch requests built here pass no hook that resets a PR-Review review.
func (c *battenCLI) haltedRowGuard() shedengine.GotoGuard {
	return func(target string) (string, error) {
		status, found, err := c.readRunStatus()
		if err != nil {
			return "", err
		}
		if !found {
			return "", errors.New("the run has no status file")
		}
		if target == status.CurrentProducer {
			return "", nil
		}
		return fmt.Sprintf("goto target %s is not the halted row %s; batten's arbiter resumes only the halted row; way forward: the run's parent runs lym batten goto %s --to %s", target, status.CurrentProducer, c.slug, target), nil
	}
}

// battenConsumeAttempt applies the arbiter attempt that a batten relaunch names.
// It parses attempt as a positive attempt number of the run,
// and it refuses any other value before it reads an attempt directory.
func (c *battenCLI) battenConsumeAttempt(_ context.Context, attempt string) error {
	number, err := strconv.Atoi(attempt)
	if err != nil || number < 1 {
		return fmt.Errorf("battencli: arbiter attempt %q is not a positive integer; %s", attempt, arbiterstop.BattenHandBackWayForward)
	}
	return shedarbiter.ConsumeAttempt(shedrun.ArbiterAttemptDir(c.location, c.slug, number), shedengine.RelaunchRequest{
		StatusPath:              c.shedPaths.StatusPath,
		LockPath:                c.shedPaths.LockPath,
		StatusLockPath:          c.shedPaths.StatusLockPath,
		Producers:               c.routing.Producers,
		RunID:                   shedrun.ResolveRunID(c.location, c.slug),
		MissingStatusWayForward: c.shedPaths.MissingStatusWayForward,
	})
}
