// drivewiring.go wires the Go driver's seams to the real run:
// the loop's step and goto, the status and lock reads, the records, reports and pause reads;
// the hand-back, the stop record and halt facts, the agents, the worktree reads and the hand-over.
// It also holds loom's hidden `drive` verb and the detached spawn of a driver.

package loomcli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shedworktree"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// driveRefusal is the refusal of a second Go driver for a run one already drives.
const driveRefusal = "loom: drive: a Go driver already drives this run; way forward: transient, `lym loom status` shows the run, and the live driver settles it"

// driveCmd builds the hidden `drive` subcommand.
func (c *loomCLI) driveCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "drive",
		Hidden:      true,
		Short:       "drive this worktree's go-seeded run, settling its stops by rule (spawned by lym loom start)",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `drive is the Go driver of a go-seeded run, spawned by lym loom start, by
lym loom resume and by a hand-over from a driver of an older build. It steps the
run through the --until-stop loop, settles each stop by a closed rule table, asks
a cold tackler agent about a stop no rule settles, and hands everything it cannot
settle back to the run's parent in a stop report.

It holds the run's driver lock for its whole life, so a second driver refuses at
once. It removes the park marker and the resume report on start.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ctx := cmd.Context()
			registerRunProcess(c.location, c.location.WorktreeName, runproc.RoleDriver)
			stale := []string{shedrun.ParkMarker(c.location, c.runID), shedrun.ResumeReport(c.location, c.runID)}
			driveLock := sheddriver.DriveLock{
				Path:        shedrun.DriverLock(c.location, c.runID),
				Stale:       stale,
				Refusal:     driveRefusal,
				RetryClause: "re-run lym loom drive or lym loom start",
			}
			clihelp.SetExit(ctx, sheddriver.DriveVerb(cmd.OutOrStdout(), driveLock, func(release func() error) (map[string]any, error) {
				deps, err := c.goDriverDepsFor(release)
				if err != nil {
					return nil, err
				}
				if _, err := sheddriver.Run(ctx, deps); err != nil {
					return nil, err
				}
				return map[string]any{"drove": true}, nil
			}))
			return nil
		},
	}
}

// driveEnvelopePath composes the path of one saved stop envelope.
// The file name, drive-envelope-<compact-timestamp>-<4-hex>.json, comes from sheddriver.EnvelopeFileName.
// It sits beside the run's drive reports.
func driveEnvelopePath(l *lymcwd.Location, runID string, now func() time.Time, rand func() string) string {
	return filepath.Join(shedrun.DriveReportsDir(l, runID), sheddriver.EnvelopeFileName(now(), rand()))
}

// The one-line recipe descriptions the tackler's prompt names under its run heading.
const (
	loomTacklerRecipe = "loom: a phased task run (discussion, plan, webster's coded batches, reviews, landing)"
	darnTacklerRecipe = "darn: a one-writer task run (one darn writer session, its review, verify and landing)"
	pawlTacklerRecipe = "pawl: a beam's life (its orch and dobby, the wait for its landing, its merge, review, description and Finalize into its parent)"

	samplerTacklerRecipe = "sampler: an interactive task run (one agent session working with the operator, its optional review, description and landing)"
)

// tacklerFor resolves the tackler settings of a run of recipe from the shed.yaml config layers under dirs.
// It also returns the one-line recipe description the tackler's prompt names.
func tacklerFor(dirs configengine.Dirs, recipe string, reg modelspec.Registry) (sheddriver.TacklerSettings, string, error) {
	shed, err := sheddriver.LoadConfig(dirs)
	if err != nil {
		return sheddriver.TacklerSettings{}, "", err
	}
	settings, err := sheddriver.ResolveTackler(shed, sheddriver.Override{}, reg)
	if err != nil {
		return sheddriver.TacklerSettings{}, "", err
	}
	if recipe == shedrun.RecipePawl {
		return settings, pawlTacklerRecipe, nil
	}
	hasSampler, err := loomrecipe.HasEngine(recipe, samplerSessionEngine)
	if err != nil {
		return sheddriver.TacklerSettings{}, "", err
	}
	if hasSampler {
		return settings, samplerTacklerRecipe, nil
	}
	hasPlan, err := loomrecipe.HasEngine(recipe, planWriteEngine)
	if err != nil {
		return sheddriver.TacklerSettings{}, "", err
	}
	if hasPlan {
		return settings, loomTacklerRecipe, nil
	}
	return settings, darnTacklerRecipe, nil
}

// loomArbiterSeam builds the arbiter seam loom hands the shed driver.
// webster reports a batch it cannot carry on only as a stuck outcome.
// A landing merge fixer reports an escalate as a halt of its own.
// So the arbiter, not the tackler, judges these stops first:
// a blocked stop at the weave row and a landing escalate, before either reaches the parent.
// No other stop is marked.
// An undecided review escalation its Bouncer recorded as the operator's alone is marked for the driver to relay at once.
// One whose segment's extra round past the hard cap is open, or was granted at it, is left to the arbiter.
// The arbiter also takes a tackler's own hand-back before the run's parent, where the settlement table allows it.
func loomArbiterSeam(arbiterDeps shedarbiter.Deps, runID string) *sheddriver.ArbiterSeam {
	seam := shedarbiter.Seam(arbiterDeps, runID, func(producer string) bool {
		return arbiterstop.EscalationEligible(producer, arbiterDeps.Stop)
	})
	seam.TakesHandBack = true
	seam.JudgesFirst = func(producer, reason string) bool {
		return producer == loomshed.NameWeave || landingshed.EscalateHalt(producer, reason)
	}
	seam.BudgetEscalation = func(producer string) (bool, error) {
		if arbiterDeps.Stop.PendingEscalation == nil {
			return false, nil
		}
		cause, _, pending, err := arbiterDeps.Stop.PendingEscalation(producer)
		return pending && cause == shedadapters.EscalationBudget, err
	}
	seam.AwaitsOperator = func(producer string) (bool, error) {
		if arbiterDeps.Stop.EscalationFacts == nil {
			return false, nil
		}
		facts, found, err := arbiterDeps.Stop.EscalationFacts(producer)
		return found && arbiterstop.AwaitsOperator(arbiterDeps.Stop.AutonomyLevel(), facts), err
	}
	return seam
}

// arbiterNoteLabel is the type label of an arbiter's board note that names none, one that lists defects left open.
// The board refuses a note that carries no type label.
const arbiterNoteLabel = "bug"

// boardNoteFiler returns the filer of an arbiter's board note on the board of the hub at hubPath, opened at each filing.
// A note whose slug the board already holds is rewritten, so a driver that files one settle twice leaves one note.
// A note to file in the task's project goes in the project of taskSlug's entry, read at the filing;
// an entry the board lacks, or one in no project, leaves the note in none.
func boardNoteFiler(hubPath, taskSlug string) func(sheddriver.ArbiterNote) error {
	return func(note sheddriver.ArbiterNote) error {
		board, err := boardengine.OpenHub(hubPath)
		if err != nil {
			return err
		}
		labels := append([]string{cmp.Or(note.Label, arbiterNoteLabel)}, note.Labels...)
		fields := map[string]any{"slug": note.Slug, "title": note.Title, "kind": boardengine.KindNote, "labels": labels, "body": note.Body}
		if note.InTaskProject {
			task, found, err := board.GetTask(taskSlug)
			if err != nil {
				return fmt.Errorf("read the project of the run's board entry %s: %w", taskSlug, err)
			}
			if found && task.Project != "" {
				fields["project"] = task.Project
			}
		}
		_, err = board.UpsertTask(fields)
		return err
	}
}

// handBackNotify returns the driver's hand-back notice seam for the run in the pair at location.
// It posts each line to the nearest live orch, stamped with the run's autonomy.
func handBackNotify(location *lymcwd.Location) func(_ sheddriver.Stop, line string) (bool, error) {
	return func(_ sheddriver.Stop, line string) (bool, error) {
		return orchcli.NotifyParentHalt(location, loomProgram, line)
	}
}

// tacklerPrompt returns what the tackler's prompt is told about the run the pre-run armed.
func (c *loomCLI) tacklerPrompt() sheddriver.TacklerPromptInput {
	return sheddriver.TacklerPromptInput{
		Slug:       seedSlug(c.location.WorktreeName),
		ParentName: c.parentName,
		Worktree:   c.location.WorktreePath(),
		TraceDir:   logger.TraceDir(),
		DriverLog:  loomengine.LoomDriverLog(c.location),
	}
}

// goDriverDepsFor assembles the Go driver's seams for the run the pre-run armed.
// release is the driver lock's early release, which the hand-over calls before it spawns its successor.
// Every closure reads on demand, and the on-disk lym path is resolved once, here.
func (c *loomCLI) goDriverDepsFor(release func() error) (sheddriver.Deps, error) {
	arbiterDeps, err := c.arbiterDepsFor()
	if err != nil {
		return sheddriver.Deps{}, err
	}
	tacklerSettings, tacklerRecipe, err := tacklerFor(fabricengine.ConfigDirs(c.location), c.recipe, c.registry)
	if err != nil {
		return sheddriver.Deps{}, err
	}
	executable, err := os.Executable()
	if err != nil {
		return sheddriver.Deps{}, fmt.Errorf("loom: drive: resolve the lym executable: %w", err)
	}
	fabricConfig, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(c.location))
	if err != nil {
		return sheddriver.Deps{}, err
	}
	timing, timingWarnings := fabricConfig.PushTiming()
	for _, warning := range timingWarnings {
		logger.Warn("loom: drive: " + warning)
	}

	location := c.location
	runID := shedrun.ResolveRunID(location, c.runID)
	settlePath := shedrun.SettleRecords(location, c.runID)
	reportRand := newDriverReportRand()
	readStatus := circlingStatusReader(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath)
	gotoGuard := c.settledGuard()
	pauseGeometry := func() (pauserecord.Geometry, error) { return hubgeom.PauseGeometry(location) }
	arbiterSeam := loomArbiterSeam(arbiterDeps, runID)
	arbiterSeam.FileNote = boardNoteFiler(location.HubPath, seedSlug(location.WorktreeName))
	recordSettlement := func(record sheddriver.SettleRecord) {
		boardengine.RecordEvents(fabriclayout.BoardDir(location.HubPath), loomengine.SettlementEventDraft(runID, record))
	}

	tacklerShuttle := sheddriver.RunnerShuttle{Runner: c.runner}
	if tenting.Inside() {
		brokered, err := pairShuttleRunner(location)
		if err != nil {
			return sheddriver.Deps{}, err
		}
		tacklerShuttle = sheddriver.RunnerShuttle{Runner: brokered}
	}

	tacklerDeps := sheddriver.TacklerDeps{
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
		ReadStatus: readStatus,
		Settings:   tacklerSettings,
		TacklerDir: shedrun.TacklerDir(location, c.runID),
		AttemptDir: func(number int) string { return shedrun.TacklerAttemptDir(location, c.runID, number) },
		MarkerPath: shedrun.TacklerMarker(location, c.runID),
		Producers:  c.routing.Producers,
		Snapshot:   func() (sheddriver.WorktreeSnapshot, error) { return shedworktree.Snapshot(location) },
		PausedWithin: func(from, to time.Time) (time.Duration, error) {
			geometry, err := pauseGeometry()
			if err != nil {
				return 0, err
			}
			coverage, err := pauserecord.ReadCoverage(geometry.RecordPath, geometry.Slug, to)
			if err != nil {
				return 0, err
			}
			return pauserecord.Excluded(coverage.Intervals, from, to), nil
		},
		Recipe:         tacklerRecipe,
		GotoRoutedFrom: true,
		GotoGuard:      gotoGuard,
		Prompt:         c.tacklerPrompt(),
		StencilsDir:    c.runDeps.Geom.StencilsDir,
		Shuttle:        tacklerShuttle,
		Now:            time.Now,
	}

	deps := sheddriver.Deps{
		RunID:       runID,
		Step:        c.driverStep,
		Goto:        c.driverGoto,
		ReadStatus:  readStatus,
		RunLockHeld: c.runLockHeld,
		SaveEnvelope: func(raw []byte) (string, error) {
			path := driveEnvelopePath(location, c.runID, time.Now, reportRand)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return "", err
			}
			return path, os.WriteFile(path, raw, 0o644)
		},
		SettlePath:         settlePath,
		RecordSettlement:   recordSettlement,
		NetworkWaitCeiling: timing.Ceiling,
		WaitRecordPath:     shedrun.DriveWaitRecord(location, c.runID),
		FrictionDir:        loomengine.LoomFrictionDir(location),
		Pause: func(now time.Time) (pauserecord.Coverage, error) {
			geometry, err := pauseGeometry()
			if err != nil {
				return pauserecord.Coverage{}, err
			}
			return pauserecord.ReadCoverage(geometry.RecordPath, geometry.Slug, now)
		},
		PauseHold: func(ctx context.Context) error {
			geometry, err := pauseGeometry()
			if err != nil {
				return err
			}
			return pauserecord.WaitUncovered(ctx, geometry.RecordPath, geometry.Slug, pauserecord.Waiter{})
		},
		NewReportPath: func() string { return driverReportPath(location, c.runID, time.Now, reportRand) },
		HandBack: sheddriver.HandBackDeps{
			Notify:       handBackNotify(location),
			OrchRecorded: func() (bool, error) { return orchcli.ParentOrchRecorded(location) },
			Park:         loomPark(loomCommitStatusDeps(location, c.runID), shedrun.ParkMarker(location, runID)),
			Now:          time.Now,
		},
		CommitRecords: func() error {
			var envelope bytes.Buffer
			if code := commitRecordsVerb(&envelope, loomCommitStatusDeps(location, c.runID)); code != 0 {
				return errors.New(strings.TrimSpace(envelope.String()))
			}
			return nil
		},
		WriteFrictionNote: func(stop sheddriver.Stop) error { return writeDrivePausedNote(c.frictionDir, runID, stop) },
		Tackler: func(stop sheddriver.Stop, reportPath string) (sheddriver.TacklerEnvelope, error) {
			call, err := sheddriver.NewTacklerCall(tacklerDeps, sheddriver.TacklerInput{RunID: runID, EnvelopePath: stop.EnvelopePath, ReportPath: reportPath, TraceCopy: stop.TraceCopy, StderrPath: stop.StderrPath})
			if err != nil {
				return sheddriver.TacklerEnvelope{}, err
			}
			return call.Settle()
		},
		ConsumeTackler: func(attemptDir string) error {
			return sheddriver.ConsumeTacklerAttempt(attemptDir, c.relaunchRequest(runID, gotoGuard))
		},
		OpenAttempts: func(key sheddriver.StopKey) (string, string, bool, error) {
			return newestAttemptsFor(shedrun.TacklerDir(location, c.runID), shedrun.ArbiterDir(location, c.runID), key)
		},
		Now: time.Now,
		Watched: func() bool {
			_, alive := readBattenWatch(shedrun.BattenWatchedMarker(location, c.runID), proc.IsAlive)
			return alive
		},
		Arbiter: arbiterSeam,
		HandOver: &sheddriver.HandOverSeam{
			OnDiskBuild: func() (buildvcs.Identity, error) { return buildvcs.OfFile(executable) },
			BuildChanged: func(onDisk buildvcs.Identity) bool {
				return shedverbs.LastStepBuildChanged(c.spec.StepsDir, onDisk)
			},
			ReleaseLock: release,
			Executable:  executable,
			SpawnSuccessor: func(executable string) error {
				_, err := c.spawnGoDriverFrom(executable)
				return err
			},
		},
		Tamper: &sheddriver.TamperSeam{
			Snapshot: func() (sheddriver.WorktreeSnapshot, error) { return shedworktree.Snapshot(location) },
			AttemptSnapshot: func(tacklerDir string) (sheddriver.WorktreeSnapshot, error) {
				attempt, err := sheddriver.ReadTacklerAttempt(tacklerDir)
				return attempt.Snapshot, err
			},
		},
		StartCheck: c.finalizeGuard(),
		HandsBack:  arbiterstop.HandsBack,
		// A landing halt names its kind on the status, and landingshed names which kinds a re-run can pass.
		TransientLandingHalt: landingshed.TransientHalt,
		// The shed loom drives restores the task branch before any row, and a failed restore halts with the history unchanged.
		PreconditionHaltsLeaveNoEntry: true,
		StopRecord:                    sheddriver.StopRecordPaths{Path: shedrun.StopRecordFile(location, c.runID), LockPath: shedrun.StopRecordLock(location, c.runID)},
		Autonomy: func() stopclass.Reading {
			reading, _ := hubgeom.AutonomyWithRefusal(location, location.WorktreeName)
			return reading
		},
		RecordHalt: func(index int, row string, facts shedengine.HaltFacts) error {
			_, err := shedengine.RecordHaltFacts(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, index, row, facts)
			return err
		},
	}
	// A beam run's Beam-Await stamps each wake it completes;
	// the stamp restarts the repair count of an interrupted stop at the row.
	if c.recipe == shedrun.RecipePawl {
		deps.CompletedWake = func(row string) (time.Time, bool, error) {
			return shedrun.ReadWakeStamp(shedrun.WakeRecord(location, c.runID), row)
		}
	}
	return deps, nil
}

// driverStep is the Go driver's step seam: the loop's waiter over the armed spec, labelled shedengine.CallerShed.
// It returns the envelope the waiter printed, or an error when it printed none.
func (c *loomCLI) driverStep(ctx context.Context, attempt string) ([]byte, error) {
	var envelope bytes.Buffer
	shedverbs.RunUntilStop(ctx, c.spec, []string{"loom", "step"}, attempt, shedengine.CallerShed, &envelope)
	if envelope.Len() == 0 {
		return nil, errors.New("the step printed no envelope")
	}
	return envelope.Bytes(), nil
}

// driverGoto is the Go driver's goto seam: it moves the run onto target, labelled shedengine.CallerShed.
func (c *loomCLI) driverGoto(ctx context.Context, target string) error {
	_, err := shedverbs.RunGoto(ctx, c.spec, target, shedengine.CallerShed)
	return err
}

// loomPark returns loom's Park seam: it commits the run's records and writes the park marker holding reportPath.
// A failed commit is logged and the marker is still written;
// only a marker that does not hold reportPath afterwards is an error.
func loomPark(commit commitStatusDeps, markerPath string) func(reportPath string) error {
	return func(reportPath string) error {
		var envelope bytes.Buffer
		if code := commitAndPark(&envelope, commit, markerPath, reportPath); code != 0 {
			logger.Warn("loom: drive: commit of the run records failed or the park marker was not written", "envelope", strings.TrimSpace(envelope.String()))
			if marker, err := os.ReadFile(markerPath); err != nil || string(marker) != reportPath {
				return fmt.Errorf("loom: drive: the park marker %s was not written: %s", markerPath, strings.TrimSpace(envelope.String()))
			}
		}
		return nil
	}
}

// writeDrivePausedNote writes the `go-driver-paused` friction note for a paused stop with no reason:
// it names the stop, its producer and its envelope.
// It is a no-op when frictionDir is empty, which turns the friction notes off.
func writeDrivePausedNote(frictionDir, runID string, stop sheddriver.Stop) error {
	if frictionDir == "" {
		return nil
	}
	friction.EnsureDir(frictionDir)
	path := friction.NotePath(frictionDir, "go-driver-paused")
	if path == "" {
		return nil
	}
	var b strings.Builder
	b.WriteString("the Go driver found run " + runID + " paused with no reason at " + stop.CurrentProducer + "\n\n")
	b.WriteString("state: " + stop.Key().State + "\n")
	b.WriteString("current_producer: " + stop.CurrentProducer + "\n")
	b.WriteString("history_entries: " + fmt.Sprint(stop.HistoryLength) + "\n")
	b.WriteString("envelope: " + stop.EnvelopePath + "\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("loom: write go-driver-paused note %s: %w", path, err)
	}
	return nil
}

// newestAttemptsFor names the newest tackler and arbiter attempt directories recorded for key.
// Both are empty when there is none; tacklerApplied reports whether the tackler attempt has the applied mark.
func newestAttemptsFor(tacklerDir, arbiterDir string, key sheddriver.StopKey) (tackler, arbiter string, tacklerApplied bool, err error) {
	tackler, tacklerApplied, err = sheddriver.NewestTacklerAttempt(tacklerDir, key)
	if err != nil {
		return "", "", false, err
	}
	arbiters, err := loomengine.ListArbiterAttempts(arbiterDir)
	if err != nil {
		return "", "", false, err
	}
	for i := len(arbiters) - 1; i >= 0; i-- {
		if arbiters[i].StopKey == key {
			arbiter = arbiters[i].Dir
			break
		}
	}
	return tackler, arbiter, tacklerApplied, nil
}

// spawnDetachedDrive starts `lym loom drive` from the lym at exe for the task worktree l as a detached process;
// its output is appended to the driver log, and it returns the pid.
// The child is reaped in the background, so a driver that exits at once never reads alive as a zombie.
func spawnDetachedDrive(l *lymcwd.Location, exe string) (int, error) {
	logPath := loomengine.LoomDriverLog(l)
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return 0, err
	}
	logFile, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	driveCmd := exec.Command(exe, "loom", "drive")
	driveCmd.Dir = l.AnchorPath()
	driveCmd.Stdout = logFile
	driveCmd.Stderr = logFile
	runHub, _ := fabricengine.ReadShortname(fabriclayout.BoltDir(l.HubPath))
	driveCmd.Env = driveEnviron(os.Environ(), runHub)
	proc.Detach(driveCmd)
	if err := driveCmd.Start(); err != nil {
		_ = logFile.Close()
		return 0, err
	}
	pid := driveCmd.Process.Pid
	logger.Info("loom: spawned detached Go driver", "pid", pid, "log", logPath)
	// The child holds its own duplicate of the log descriptor.
	_ = logFile.Close()
	go func() { _ = driveCmd.Wait() }()
	return pid, nil
}

// driveEnviron returns the environment of the detached driver of a run in the hub whose shortname is runHub.
// It is nil, the spawner's own environment, unless environ names a strand of another hub.
// Then it is environ without the strand name, so the driver acts as no session of that other hub.
// With runHub empty, as for a hub with no shortname record, it is nil.
func driveEnviron(environ []string, runHub string) []string {
	prefix := agentname.StrandNameEnv + "="
	named := func(entry string) bool { return strings.HasPrefix(entry, prefix) }
	index := slices.IndexFunc(environ, named)
	if runHub == "" || index < 0 {
		return nil
	}
	if name, err := agentname.Parse(strings.TrimPrefix(environ[index], prefix)); err == nil && name.Shortname == runHub {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(environ), named)
}
