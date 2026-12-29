// reflect.go implements dobby's friction reflection step over the hub friction directory the machine's dobbies share.
// It starts one reflection agent over the notes of several runs and settles it on its report or deadline.
// It backs off after a failed attempt.

package dobbyengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/frictionengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// reflectionAttemptLayout names an attempt directory by its start's UTC time.
	reflectionAttemptLayout = "20060102T150405Z"
	// reflectionStaleAfter is how long past its deadline a reflection record stands before any dobby clears it.
	reflectionStaleAfter = 24 * time.Hour
	// reflectionBackoffCap caps the wait before the next reflection after failed attempts.
	reflectionBackoffCap = 24 * time.Hour
)

// errReflectionReplaced is the record update's refusal when the record names another attempt than the started agent's.
var errReflectionReplaced = errors.New("the reflection record names another attempt")

// FrictionReflectDeps are the seams of the friction reflection step.
// A nil Shuttle runs no reflection step.
type FrictionReflectDeps struct {
	// Shuttle starts and stops the reflection agent.
	Shuttle AgentShuttle
	// Config reads the dobby worktree's current friction reflection settings.
	Config func() (FrictionReflectConfig, error)
	// Resolve resolves the reflection model's model-spec to the model choice the agent launches with.
	Resolve func(spec string) (shuttleengine.ModelChoice, error)
}

// FrictionReflectConfig holds the settings the reflection step reads:
// the dobby worktree's `loom.friction` and the hub's `selfreport.agent_issues`.
type FrictionReflectConfig struct {
	// AgentIssues is `selfreport.agent_issues`, what the agent does with each problem it finds.
	// A mode that lets agents hand over no report starts no reflection.
	AgentIssues selfreportconfig.Mode
	// Model is `loom.friction.model`, the reflection agent's model-spec; empty starts no reflection.
	Model string
	// TimeoutMin is the agent's window in minutes and the first wait after a failed attempt.
	// It is `loom.friction.timeout_min` with 0, which defers to the shuttle run timeout, already resolved;
	// a value below 1 starts no reflection.
	TimeoutMin int
	// ReflectEvery is `loom.friction.reflect_every`, the runs whose handed-on notes start a reflection.
	ReflectEvery int
}

// FrictionReflection is the covered-notes record of the reflection in flight over the hub friction directory.
// A record with no Starter holds none in flight.
type FrictionReflection struct {
	// Starter is the root of the worktree whose dobby started the reflection, which alone settles it.
	Starter string `json:"starter,omitempty"`
	// Notes are the paths, in the hub friction directory, of the notes the reflection covers.
	Notes []string `json:"notes,omitempty"`
	// AttemptDir is the attempt directory under the starter's `.lym` that holds the copies and the report.
	AttemptDir string `json:"attempt_dir,omitempty"`
	// ReportPath is the agent's report in the attempt directory.
	ReportPath string `json:"report_path,omitempty"`
	// Deadline is when the agent is due to have written its report, before its waits at a usage limit move it.
	Deadline time.Time `json:"deadline,omitzero"`
	// StrandGUID is the agent's strand, empty until the start is recorded.
	StrandGUID string `json:"strand_guid,omitempty"`
}

// FrictionRetry is the reflection's retry state: the failed attempts in a row and when the next may start.
type FrictionRetry struct {
	Failures  int       `json:"failures,omitempty"`
	NextStart time.Time `json:"next_start,omitzero"`
}

// pendingReflection is a reflection whose record is written, and whose agent starts once the lock is released.
type pendingReflection struct {
	record FrictionReflection
	spec   shuttleengine.Spec
	runs   int
}

// frictionReflectStep runs the friction reflection under the hub friction directory's lock.
// A dobby that does not get the lock skips the step for the tick.
// With a reflection in flight, the starter's own dobby settles it.
// Any other dobby leaves it alone, unless the starter's worktree is gone or the deadline passed a day ago:
// it then clears the record and keeps every note.
// With none in flight it starts one once enough runs handed on notes.
// At most one reflection is in flight.
func (d *daemon) frictionReflectStep(now time.Time) error {
	if d.deps.FrictionReflect.Shuttle == nil || d.geom.HubFrictionRunsDir == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(d.geom.HubFrictionLock), 0o755); err != nil {
		return err
	}
	held, acquired, err := lock.TryAcquireWriteLock(d.geom.HubFrictionLock)
	if err != nil || !acquired {
		return err
	}
	pending, err := d.reflectUnderLock(now)
	if releaseErr := held.Release(); err == nil && releaseErr != nil {
		err = fmt.Errorf("release the hub friction lock: %w", releaseErr)
	}
	if err != nil || pending == nil {
		return err
	}
	return d.startReflectionAgent(now, *pending)
}

// reflectUnderLock settles or skips the reflection in flight, or prepares a new one, under the hub friction lock.
// It returns the reflection to start once the lock is released, nil when none starts.
func (d *daemon) reflectUnderLock(now time.Time) (*pendingReflection, error) {
	record, err := d.readReflection()
	if err != nil {
		return nil, err
	}
	if record.Starter == "" {
		return d.prepareReflection(now)
	}
	if record.Starter != d.geom.WorktreeRoot {
		return nil, d.clearForeignReflection(now, record)
	}
	return nil, d.settleReflection(now, record)
}

// clearForeignReflection clears the record of a reflection another dobby started and keeps every note.
// It does so once the starter's worktree is gone or the record's deadline passed a day ago.
// It stops no agent, since only the starter can find the agent's run.
func (d *daemon) clearForeignReflection(now time.Time, record FrictionReflection) error {
	gone := worktreeRootGone(record.Starter)
	if !gone && !now.After(record.Deadline.Add(reflectionStaleAfter)) {
		return nil
	}
	if err := d.clearReflection(); err != nil {
		return err
	}
	why := "its deadline passed a day ago"
	if gone {
		why = "its starter's worktree is gone"
	}
	d.logLine(now, fmt.Sprintf("friction reflection of %s cleared, since %s; its notes stay for the next reflection", record.Starter, why))
	return nil
}

// settleReflection settles the starter's own reflection.
// A report ends the agent and deletes the covered notes, the run directories left with none and the older attempts.
// It also resets the retry state.
// A deadline passed, moved later by the agent's waits at a usage limit, ends the agent and counts a failed attempt;
// every note stays for the next reflection.
// Otherwise the agent is still running, and the dobby counts as busy.
// Such an agent whose line never reached its session may be ended, and the next tick starts another.
func (d *daemon) settleReflection(now time.Time, record FrictionReflection) error {
	if _, err := os.Stat(record.ReportPath); err == nil {
		return d.settleReflectionReport(now, record)
	}
	deadline := record.Deadline
	if record.StrandGUID != "" {
		deadline = d.reflectionLife(record.StrandGUID).deadline(deadline, now)
	}
	if now.Before(deadline) {
		d.busy = true
		if record.StrandGUID == "" {
			return nil
		}
		return d.restartUndeliveredReflection(now, record.StrandGUID)
	}
	return d.failReflection(now, record)
}

// restartUndeliveredReflection ends the agent guid when its line never reached its session.
// It clears the record, keeps every note and counts no failed attempt, so another agent is due at once.
func (d *daemon) restartUndeliveredReflection(now time.Time, guid string) error {
	agent := d.reflectionLife(guid)
	if !agent.lineLost(now, &d.reflectionLine) {
		return nil
	}
	if err := d.clearReflection(); err != nil {
		return err
	}
	agent.stop()
	agent.noteLineRestart(now, &d.reflectionLine)
	return nil
}

// settleReflectionReport ends the agent of record, whose report exists, and deletes the notes it covered.
// It also deletes each run directory left with no note but temp-named files and every older attempt directory.
func (d *daemon) settleReflectionReport(now time.Time, record FrictionReflection) error {
	d.stopReflectionStrand(record.StrandGUID)
	for _, path := range record.Notes {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("delete a covered friction note: %w", err)
		}
	}
	if err := removeNotelessRunDirs(d.geom.HubFrictionRunsDir); err != nil {
		return err
	}
	if err := removeAttemptsBut(d.geom.FrictionReflectDir, filepath.Base(record.AttemptDir)); err != nil {
		return err
	}
	if err := d.clearReflection(); err != nil {
		return err
	}
	if err := state.WriteJSON(d.geom.FrictionReflectRetry, lockPath(d.geom.FrictionReflectRetry), FrictionRetry{}); err != nil {
		return err
	}
	d.logLine(now, fmt.Sprintf("friction reflection over %d notes reported: %s", len(record.Notes), record.ReportPath))
	return nil
}

// failReflection ends the agent of record, past its deadline with no report, and clears the record.
// It also counts a failed attempt.
// The next start waits `loom.friction.timeout_min`, at least a minute, doubled for each further failure up to a day.
// Settings that do not load make that wait a day, so the settle never depends on them.
func (d *daemon) failReflection(now time.Time, record FrictionReflection) error {
	timeout := reflectionBackoffCap
	cfg, err := d.deps.FrictionReflect.Config()
	if err != nil {
		logger.Warn("dobbyengine: the friction reflection settings do not load, so the next start waits the longest backoff", "worktree", d.geom.WorktreeName, "error", err)
	} else {
		timeout = max(time.Duration(cfg.TimeoutMin)*time.Minute, time.Minute)
	}
	retryPath, retryLock := d.geom.FrictionReflectRetry, lockPath(d.geom.FrictionReflectRetry)
	var retry FrictionRetry
	count := func(current FrictionRetry, _ bool) (FrictionRetry, error) {
		current.Failures++
		current.NextStart = now.Add(reflectionBackoff(timeout, current.Failures))
		retry = current
		return current, nil
	}
	// Counted before the record is cleared, so a failed write leaves the record to settle again.
	err = state.UpdateJSON(retryPath, retryLock, count)
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("dobbyengine: the friction reflection retry state does not decode and is replaced", "path", retryPath, "error", err)
		next, _ := count(FrictionRetry{}, false)
		err = state.WriteJSON(retryPath, retryLock, next)
	}
	if err != nil {
		return err
	}
	d.stopReflectionStrand(record.StrandGUID)
	if err := d.clearReflection(); err != nil {
		return err
	}
	d.logLine(now, fmt.Sprintf("friction reflection failed attempt %d gave no report by its deadline; its notes stay, and the next starts at %s",
		retry.Failures, retry.NextStart.UTC().Format(time.RFC3339)))
	return nil
}

// reflectionBackoff returns the wait before the next reflection after failures failed attempts in a row:
// timeout after the first, doubled after each further one, capped at a day.
func reflectionBackoff(timeout time.Duration, failures int) time.Duration {
	wait := timeout
	for range failures - 1 {
		if wait >= reflectionBackoffCap {
			break
		}
		wait *= 2
	}
	return min(wait, reflectionBackoffCap)
}

// prepareReflection copies the handed-on notes into a fresh attempt directory and writes the record naming them.
// It does so when the hub lets agents report, the model is set and the retry state's next start has passed.
// At least `loom.friction.reflect_every` run directories must hold notes too.
// It returns the reflection to start, nil when none is due.
func (d *daemon) prepareReflection(now time.Time) (*pendingReflection, error) {
	seams := d.deps.FrictionReflect
	cfg, err := seams.Config()
	if err != nil {
		return nil, fmt.Errorf("read the friction reflection settings: %w", err)
	}
	reportCommand := cfg.AgentIssues.AgentCommand()
	if reportCommand == "" || cfg.Model == "" || cfg.ReflectEvery < 1 || cfg.TimeoutMin < 1 {
		return nil, nil
	}
	retry, _, err := state.ReadJSON[FrictionRetry](d.geom.FrictionReflectRetry, lockPath(d.geom.FrictionReflectRetry))
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("dobbyengine: the friction reflection retry state does not decode and reads as absent", "path", d.geom.FrictionReflectRetry, "error", err)
		retry, err = FrictionRetry{}, nil
	}
	if err != nil {
		return nil, err
	}
	if now.Before(retry.NextStart) {
		return nil, nil
	}
	notes, err := frictionengine.ScanRuns(d.geom.HubFrictionRunsDir)
	if err != nil {
		return nil, err
	}
	var slugs []string
	for _, note := range notes {
		if len(slugs) == 0 || slugs[len(slugs)-1] != note.Slug {
			slugs = append(slugs, note.Slug)
		}
	}
	if len(slugs) < cfg.ReflectEvery {
		return nil, nil
	}
	choice, err := seams.Resolve(cfg.Model)
	if err != nil {
		return nil, fmt.Errorf("resolve the friction reflection model %q: %w", cfg.Model, err)
	}
	engine, err := seams.Shuttle.EngineName(choice)
	if err != nil {
		return nil, fmt.Errorf("resolve the friction reflection agent's engine: %w", err)
	}
	orch := ""
	if d.deps.NearestOrch != nil {
		if orch, err = d.deps.NearestOrch(); err != nil {
			return nil, fmt.Errorf("read the nearest live orch: %w", err)
		}
	}
	attempt := filepath.Join(d.geom.FrictionReflectDir, now.UTC().Format(reflectionAttemptLayout))
	// A directory left by an attempt started in the same second may hold its report, which this agent must not be read as.
	if err := os.RemoveAll(attempt); err != nil {
		return nil, err
	}
	attemptRuns := filepath.Join(attempt, filepath.Base(d.geom.HubFrictionRunsDir))
	for _, slug := range slugs {
		if err := friction.CopyNotes(filepath.Join(d.geom.HubFrictionRunsDir, slug), filepath.Join(attemptRuns, slug), nil, nil); err != nil {
			return nil, err
		}
	}
	reportPath := filepath.Join(attempt, friction.ReportFileName)
	prompt, err := frictionengine.ReflectionPrompt(d.deps.StencilsDir, engine, frictionengine.PromptInput{
		RunsDir: attemptRuns, Notes: notes, ReportPath: reportPath, IssueCommand: reportCommand, Parent: orch,
	})
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(cfg.TimeoutMin) * time.Minute
	record := FrictionReflection{Starter: d.geom.WorktreeRoot, AttemptDir: attempt, ReportPath: reportPath, Deadline: now.Add(timeout)}
	for _, note := range notes {
		record.Notes = append(record.Notes, filepath.Join(d.geom.HubFrictionRunsDir, note.Slug, note.Name))
	}
	if err := state.WriteJSON(d.geom.FrictionReflectRecord, lockPath(d.geom.FrictionReflectRecord), record); err != nil {
		return nil, err
	}
	return &pendingReflection{record: record, spec: frictionengine.ReflectionSpec(prompt, reportPath, engine, choice, timeout), runs: len(slugs)}, nil
}

// startReflectionAgent starts the agent of pending and adds its strand to the record.
func (d *daemon) startReflectionAgent(now time.Time, pending pendingReflection) error {
	launch := func() (string, error) {
		guid, err := d.deps.FrictionReflect.Shuttle.Start(pending.spec)
		if err != nil {
			return "", fmt.Errorf("start the friction reflection agent: %w", err)
		}
		return guid, nil
	}
	record := func(guid string) error {
		err := state.UpdateJSON(d.geom.FrictionReflectRecord, lockPath(d.geom.FrictionReflectRecord), func(current FrictionReflection, _ bool) (FrictionReflection, error) {
			if current.AttemptDir != pending.record.AttemptDir {
				return current, errReflectionReplaced
			}
			current.StrandGUID = guid
			return current, nil
		})
		if err != nil {
			return fmt.Errorf("record the friction reflection agent's strand: %w", err)
		}
		return nil
	}
	if err := d.reflectionLife("").start(launch, record); err != nil {
		return err
	}
	d.busy = true
	logger.Info("dobbyengine: the friction reflection agent started", "worktree", d.geom.WorktreeName, "notes", len(pending.record.Notes), "report", pending.record.ReportPath)
	d.logLine(now, fmt.Sprintf("friction reflection started over %d notes of %d runs: %s", len(pending.record.Notes), pending.runs, pending.record.ReportPath))
	return nil
}

// readReflection reads the covered-notes record; an absent record holds none in flight.
// A record that does not decode reads as absent with one Warn, and the next record write replaces it.
func (d *daemon) readReflection() (FrictionReflection, error) {
	record, _, err := state.ReadJSON[FrictionReflection](d.geom.FrictionReflectRecord, lockPath(d.geom.FrictionReflectRecord))
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("dobbyengine: the friction reflection record does not decode and reads as absent", "path", d.geom.FrictionReflectRecord, "error", err)
		return FrictionReflection{}, nil
	}
	return record, err
}

// clearReflection rewrites the covered-notes record as one with no reflection in flight.
func (d *daemon) clearReflection() error {
	return state.WriteJSON(d.geom.FrictionReflectRecord, lockPath(d.geom.FrictionReflectRecord), FrictionReflection{})
}

// reflectionLife returns the life of the reflection agent of strand guid, which is empty before its start.
func (d *daemon) reflectionLife(guid string) agentLife {
	return agentLife{
		d: d, shuttle: d.deps.FrictionReflect.Shuttle, guid: guid,
		title: "the friction reflection agent", name: "friction reflection agent " + guid,
	}
}

// stopReflectionStrand ends the reflection agent's strand when one is recorded.
func (d *daemon) stopReflectionStrand(guid string) {
	if guid != "" {
		d.reflectionLife(guid).stop()
	}
}

// removeNotelessRunDirs removes each run directory under runsDir that holds no entry or only temp-named files.
func removeNotelessRunDirs(runsDir string) error {
	runs, err := os.ReadDir(runsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, run := range runs {
		if !run.IsDir() {
			continue
		}
		dir := filepath.Join(runsDir, run.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		noteless := true
		for _, entry := range entries {
			noteless = noteless && entry.Type().IsRegular() && friction.IsCopyTempName(entry.Name())
		}
		if noteless {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
	}
	return nil
}

// removeAttemptsBut removes every attempt directory under attemptsDir but the one named keep.
func removeAttemptsBut(attemptsDir, keep string) error {
	entries, err := os.ReadDir(attemptsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.Name() == keep {
			continue
		}
		if err := os.RemoveAll(filepath.Join(attemptsDir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}
