// runner.go runs the KWin scripts through qdbus6, one at a time per user, and reads their reports.

package kwinplace

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
)

// The files the runner keeps in the per-user state directory.
const (
	scriptLockFileName   = "kwinscript.lock"
	loadedScriptFileName = "kwinscript.loaded"
	queryCacheFileName   = "kwinquery.json"
	queryCacheLockName   = "kwinquery.lock"
)

// What a script run sends to KWin and reads from the journal.
const (
	pluginNamePrefix = "lym-kwinplace-"
	kwinService      = "org.kde.KWin"
	scriptingObject  = "/Scripting"
	kwinJournalUnit  = "plasma-kwin_wayland.service"
)

// journalAccessDeniedHint is the text journalctl writes to standard error when this user may open none of the user's journal files.
const journalAccessDeniedHint = "No journal files were opened due to insufficient permissions"

// The production bounds of a script run.
const (
	defaultCallTimeout    = 5 * time.Second
	defaultScriptLockWait = 30 * time.Second
	defaultJournalWait    = 5 * time.Second
	defaultJournalPoll    = 250 * time.Millisecond
	defaultUnloadWait     = 2 * time.Second
	defaultUnloadPoll     = 250 * time.Millisecond
)

// ErrScriptTimeout reports that a script's end marker did not reach the session bus or the journal in time.
var ErrScriptTimeout = errors.New("kwinplace: no end marker within the bound")

// ErrJournalUnreadable reports that this user may not read the user journal a script logs its report to.
// The error may come joined with ErrScriptTimeout.
var ErrJournalUnreadable = errors.New("kwinplace: the user journal is not readable by this user")

// ErrScriptMissedWindow reports that a script armed before a launch was still loaded when it was disarmed.
// Such a script has not moved the window it was loaded for.
var ErrScriptMissedWindow = errors.New("kwinplace: the script armed before the launch was still loaded when it was disarmed")

// errScriptLockBusy reports that another script run holds the script lock.
var errScriptLockBusy = errors.New("kwinplace: another script run holds the script lock")

// LeftoverScriptError reports a script an earlier run left in KWin that was not seen to unload.
// No script is loaded while it stays.
type LeftoverScriptError struct {
	// Plugin is the plugin name the script is loaded under.
	Plugin string
	// Err is why the script's load state could not be read, nil when KWin answered that it is loaded.
	Err error
}

// Error names the plugin, what is known of its state and how to unload it by hand.
func (e *LeftoverScriptError) Error() string {
	state := "is still loaded"
	if e.Err != nil {
		state = fmt.Sprintf("may still be loaded, as its load state could not be read (%v)", e.Err)
	}
	return fmt.Sprintf("kwinplace: KWin script %s %s; run `%s %s %s unloadScript %s`, then the next placement runs again",
		e.Plugin, state, qdbusProgram, kwinService, scriptingObject, e.Plugin)
}

// Unwrap returns why the load state could not be read.
func (e *LeftoverScriptError) Unwrap() error {
	return e.Err
}

// Runner runs KWin scripts and reads the screen setup.
// Runners sharing a state directory, in one process or many, run their scripts one at a time.
type Runner struct {
	stateDir string
	exec     func(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)
	// openReports opens the back channel a script run's report arrives on past the journal, within the bound given.
	openReports func(ctx context.Context, within time.Duration) (reportChannel, error)
	now         func() time.Time
	sleep       func(time.Duration)
	newRunID    func() string

	callTimeout    time.Duration
	scriptLockWait time.Duration
	journalWait    time.Duration
	journalPoll    time.Duration
	unloadWait     time.Duration
	unloadPoll     time.Duration
}

// NewRunner returns the runner that reaches this user's KWin session.
func NewRunner() (*Runner, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return nil, fmt.Errorf("kwinplace: state directory: %w", err)
	}
	return &Runner{
		stateDir:       stateDir,
		exec:           execLogged,
		openReports:    openSessionBusReports,
		now:            time.Now,
		sleep:          time.Sleep,
		newRunID:       randomRunID,
		callTimeout:    defaultCallTimeout,
		scriptLockWait: defaultScriptLockWait,
		journalWait:    defaultJournalWait,
		journalPoll:    defaultJournalPoll,
		unloadWait:     defaultUnloadWait,
		unloadPoll:     defaultUnloadPoll,
	}, nil
}

// execLogged runs one program with args and returns its standard output, its standard error and the error the run ended with.
// The program is stopped when ctx is done.
func execLogged(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	logger.Debug("kwinplace: spawning", "program", name, "args", args)
	var stderr bytes.Buffer
	command := exec.CommandContext(ctx, name, args...)
	command.Stderr = &stderr
	output, err := command.Output()
	logger.Debug("kwinplace: ended", "program", name, "error", err)
	return output, stderr.Bytes(), err
}

// randomRunID returns a random run identifier of twelve lowercase hexadecimal digits.
func randomRunID() string {
	var id [6]byte
	// rand.Read of crypto/rand never returns an error.
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

// queryCache is the last query's report, kept so one query serves every process waiting for the script lock.
type queryCache struct {
	TilingOutput string    `json:"tilingOutput"`
	EndedAt      time.Time `json:"endedAt"`
	Snapshot     Snapshot  `json:"snapshot"`
}

// Query returns a snapshot of KWin's state with the tiles of the output named tilingOutput, and when its report ended.
// If a report for the same output ended after `after`, that report is returned and no script is loaded.
// It waits at most within for the script lock.
// For an output KWin lacks, the error is ErrNoTilingOutput.
func (r *Runner) Query(ctx context.Context, tilingOutput string, after time.Time, within time.Duration) (Snapshot, time.Time, error) {
	scriptLock, err := r.lockScripts(ctx, within)
	if err != nil {
		return Snapshot{}, time.Time{}, err
	}
	defer scriptLock.Release()

	cachePath := filepath.Join(r.stateDir, queryCacheFileName)
	cacheLockPath := filepath.Join(r.stateDir, queryCacheLockName)
	cached, found, err := state.ReadJSON[queryCache](cachePath, cacheLockPath)
	if err != nil {
		logger.Warn("kwinplace: unreadable query report, querying again", "path", cachePath, "error", err)
	} else if found && cached.TilingOutput == tilingOutput && cached.EndedAt.After(after) {
		return cached.Snapshot, cached.EndedAt, nil
	}

	lines, err := r.runLocked(ctx, func(runID string, to ReportTarget) string { return QueryScript(runID, to, tilingOutput) }, false)
	if err != nil {
		return Snapshot{}, time.Time{}, err
	}
	snapshot, err := ParseQueryReport(lines)
	if err != nil {
		return Snapshot{}, time.Time{}, err
	}
	ended := r.now()
	if err := state.WriteJSON(cachePath, cacheLockPath, queryCache{TilingOutput: tilingOutput, EndedAt: ended, Snapshot: snapshot}); err != nil {
		logger.Warn("kwinplace: query report not shared", "path", cachePath, "error", err)
	}
	return snapshot, ended, nil
}

// Apply carries out order in KWin and returns what the script reports.
func (r *Runner) Apply(ctx context.Context, order ApplyOrder) (ApplyReport, error) {
	lines, err := r.runScript(ctx, func(runID string, to ReportTarget) string { return ApplyScript(runID, to, order) }, r.scriptLockWait)
	if err != nil {
		return ApplyReport{}, err
	}
	return ParseApplyReport(lines)
}

// Arm loads the script that puts the Konsole window titled title on desktop of tilingOutput as KWin adds it.
// An empty desktop moves the window nowhere.
// Either way the script keeps the focus on the window that held it, so the new window opens in the background.
// It leaves the script loaded once it reports that it waits, and returns the plugin name it is loaded under.
// The script unloads itself once it has seen the window.
// `Disarm` unloads one that never saw it.
// It waits at most within for the script lock.
func (r *Runner) Arm(ctx context.Context, tilingOutput, desktop, title string, within time.Duration) (string, error) {
	scriptLock, err := r.lockScripts(ctx, within)
	if err != nil {
		return "", err
	}
	defer scriptLock.Release()
	var plugin string
	lines, err := r.runLocked(ctx, func(runID string, to ReportTarget) string {
		plugin = pluginNamePrefix + runID
		return ArmScript(runID, to, plugin, tilingOutput, desktop, title)
	}, true)
	if err != nil {
		return "", err
	}
	if err := ParseArmReport(lines); err != nil {
		unloadErr := r.unloadPlugin(ctx, plugin)
		if unloadErr != nil {
			// A kept script is no longer recorded as loaded, so it is recorded again for the next run to unload.
			if writeErr := fsx.AtomicWriteBytes(filepath.Join(r.stateDir, loadedScriptFileName), []byte(plugin)); writeErr != nil {
				logger.Warn("kwinplace: script left loaded not recorded, so no later run unloads it", "plugin", plugin, "error", writeErr)
			}
		}
		return "", errors.Join(err, unloadErr)
	}
	return plugin, nil
}

// Disarm unloads the script loaded under plugin, and returns nil once it has left KWin.
// A plugin already gone is left at once.
// A plugin still loaded after a short grace has not moved its window.
// The error then is ErrScriptMissedWindow itself, or holds it joined with the error of an unload that failed.
func (r *Runner) Disarm(ctx context.Context, plugin string) error {
	missed := r.stillLoadedAfterGrace(ctx, plugin)
	err := r.unloadPlugin(ctx, plugin)
	switch {
	case !missed:
		return err
	case err == nil:
		return ErrScriptMissedWindow
	default:
		return errors.Join(ErrScriptMissedWindow, err)
	}
}

// stillLoadedAfterGrace reports whether plugin is still loaded after a short grace.
// A failed read reports false.
// Cancelling ctx does not stop it, since a loaded plugin must still be unloaded.
func (r *Runner) stillLoadedAfterGrace(ctx context.Context, plugin string) bool {
	ctx = context.WithoutCancel(ctx)
	for read := 0; read < 2; read++ {
		if read > 0 {
			r.sleep(r.unloadPoll)
		}
		answer, err := r.call(ctx, qdbusProgram, kwinService, scriptingObject, "isScriptLoaded", plugin)
		if err != nil || strings.TrimSpace(string(answer)) != "true" {
			return false
		}
	}
	return true
}

// ReadTilingOutput returns the name of the screen KDE ranks first.
func (r *Runner) ReadTilingOutput(ctx context.Context) (string, error) {
	output, err := r.call(ctx, kscreenProgram, "-j")
	if err != nil {
		return "", err
	}
	return TilingOutput(output)
}

// runScript runs one script under the script lock and returns the lines of its report.
// It waits at most within for the lock.
func (r *Runner) runScript(ctx context.Context, script func(runID string, to ReportTarget) string, within time.Duration) ([]string, error) {
	scriptLock, err := r.lockScripts(ctx, within)
	if err != nil {
		return nil, err
	}
	defer scriptLock.Release()
	return r.runLocked(ctx, script, false)
}

// lockScripts takes the script lock and returns it.
// It waits at most within for the lock.
// The caller releases the returned lock.
func (r *Runner) lockScripts(ctx context.Context, within time.Duration) (*lock.FileLock, error) {
	if err := os.MkdirAll(r.stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("kwinplace: state directory: %w", err)
	}
	lockPath := filepath.Join(r.stateDir, scriptLockFileName)
	scriptLock, taken, err := acquireWithin(ctx, lockPath, min(within, r.scriptLockWait), lock.AcquireWriteLock)
	if err != nil {
		return nil, fmt.Errorf("kwinplace: script lock: %w", err)
	}
	if !taken {
		return nil, fmt.Errorf("%w (%s)", errScriptLockBusy, lock.HolderNote(lockPath))
	}
	return scriptLock, nil
}

// runLocked runs one script and returns the lines of its report.
// The caller must hold the script lock.
// A script loads only after the one an earlier run recorded as loaded has unloaded.
// With `keep`, the script stays loaded once its report has ended, and is no longer recorded as loaded.
// Any other run unloads its script however it ends.
// The script sends its report over a session-bus channel when one opens.
// Otherwise the report is read from the journal alone.
func (r *Runner) runLocked(ctx context.Context, script func(runID string, to ReportTarget) string, keep bool) ([]string, error) {
	loadedPath := filepath.Join(r.stateDir, loadedScriptFileName)
	leftover, err := os.ReadFile(loadedPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("kwinplace: read the loaded script's name: %w", err)
	}
	if name := strings.TrimSpace(string(leftover)); name != "" {
		if err := r.unload(ctx, name); err != nil {
			return nil, err
		}
	}

	reports, busErr := r.openReports(ctx, r.callTimeout)
	target := ReportTarget{}
	if busErr != nil {
		logger.Warn("kwinplace: no report channel on the session bus, so the report is read from the journal alone", "error", busErr)
	} else {
		defer reports.Close()
		target = reportTargetFor(reports.Destination())
	}

	runID := r.newRunID()
	plugin := pluginNamePrefix + runID
	file, err := writeScriptFile(script(runID, target))
	if err != nil {
		return nil, err
	}
	defer os.Remove(file)
	if err := fsx.AtomicWriteBytes(loadedPath, []byte(plugin)); err != nil {
		return nil, fmt.Errorf("kwinplace: record the loaded script's name: %w", err)
	}

	loadedAt := r.now()
	// A load that fails or times out may still have loaded the script, so every exit from here unloads it,
	// but that of a kept script whose report ended.
	kept := false
	defer func() {
		if !kept {
			r.unload(ctx, plugin)
		}
	}()
	answer, err := r.call(ctx, qdbusProgram, kwinService, scriptingObject, "loadScript", file, plugin)
	if err != nil {
		return nil, err
	}
	id, err := strconv.Atoi(strings.TrimSpace(string(answer)))
	if err != nil || id < 0 {
		return nil, fmt.Errorf("kwinplace: KWin refused to load script %s: answer %q", plugin, strings.TrimSpace(string(answer)))
	}
	if _, err := r.call(ctx, qdbusProgram, kwinService, scriptingObject+"/Script"+strconv.Itoa(id), "run"); err != nil {
		return nil, err
	}
	lines, err := r.readReport(ctx, runID, loadedAt, reports)
	if errors.Is(err, ErrJournalUnreadable) && busErr != nil {
		err = fmt.Errorf("%w; no report channel on the session bus stood in for it: %v", err, busErr)
	}
	if err != nil || !keep {
		return lines, err
	}
	kept = true
	// A script still recorded would be unloaded by the next run as an earlier run's leftover.
	if err := fsx.AtomicWriteBytes(loadedPath, nil); err != nil {
		logger.Warn("kwinplace: kept script's name not cleared, so the next script run unloads it", "plugin", plugin, "error", err)
	}
	return lines, nil
}

// writeScriptFile writes script to a new temporary file and returns the file's name.
// The file stays on disk until the caller removes it.
func writeScriptFile(script string) (string, error) {
	file, err := lymtemp.CreateTemp("kwinplace-*.js")
	if err != nil {
		return "", fmt.Errorf("kwinplace: script file: %w", err)
	}
	_, writeErr := file.WriteString(script)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", errors.Join(fmt.Errorf("kwinplace: script file: %w", err), os.Remove(file.Name()))
	}
	return file.Name(), nil
}

// readReport returns the report lines of the run runID once its end marker has arrived.
// `reports` may be nil, for a run with no report channel.
// The lines come from `reports`, or from the unit's journal lines from `since` on.
// Whichever holds the end marker first gives the lines.
func (r *Runner) readReport(ctx context.Context, runID string, since time.Time, reports reportChannel) ([]string, error) {
	deadline := r.now().Add(r.journalWait)
	readJournal := true
	var journalErr error
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if reports != nil {
			if lines, ended := reports.Lines(runID); ended {
				return lines, nil
			}
		}
		if readJournal {
			journal, stderr, err := r.callCapturing(ctx, journalctlProgram, "--user", "-u", kwinJournalUnit, "--since", "@"+strconv.FormatInt(since.Unix(), 10), "-o", "cat")
			if bytes.Contains(stderr, []byte(journalAccessDeniedHint)) {
				err = fmt.Errorf("%w: journalctl says %q", ErrJournalUnreadable, strings.TrimSpace(string(stderr)))
			}
			switch {
			case err != nil && reports == nil:
				return nil, err
			case err != nil:
				logger.Info("kwinplace: the journal is not read for this run, whose report is awaited on the session bus", "error", err)
				journalErr = err
				readJournal = false
			default:
				if lines, ended := ReportLines(journal, runID); ended {
					return lines, nil
				}
			}
		}
		if !r.now().Before(deadline) {
			if journalErr != nil {
				return nil, fmt.Errorf("%w; the journal was dropped from the wait: %w", ErrScriptTimeout, journalErr)
			}
			return nil, ErrScriptTimeout
		}
		r.sleep(r.journalPoll)
	}
}

// unload asks KWin to drop the plugin and returns nil once it has left.
// The record of the loaded script is emptied once it has left.
func (r *Runner) unload(ctx context.Context, plugin string) error {
	if err := r.unloadPlugin(ctx, plugin); err != nil {
		return err
	}
	if err := fsx.AtomicWriteBytes(filepath.Join(r.stateDir, loadedScriptFileName), nil); err != nil {
		logger.Warn("kwinplace: loaded script's name not cleared", "plugin", plugin, "error", err)
	}
	return nil
}

// unloadPlugin asks KWin to drop the plugin and returns nil once it has left.
// A plugin not seen to leave within the bound returns a *LeftoverScriptError.
// Cancelling ctx does not stop it, so a cancelled run still unloads its plugin.
func (r *Runner) unloadPlugin(ctx context.Context, plugin string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.unloadWait+r.callTimeout)
	defer cancel()
	if _, err := r.call(ctx, qdbusProgram, kwinService, scriptingObject, "unloadScript", plugin); err != nil {
		logger.Warn("kwinplace: unload failed", "plugin", plugin, "error", err)
	}
	deadline := r.now().Add(r.unloadWait)
	for {
		answer, err := r.call(ctx, qdbusProgram, kwinService, scriptingObject, "isScriptLoaded", plugin)
		if err == nil && strings.TrimSpace(string(answer)) == "false" {
			return nil
		}
		if !r.now().Before(deadline) {
			logger.Warn("kwinplace: script not seen to unload", "plugin", plugin, "error", err)
			return &LeftoverScriptError{Plugin: plugin, Err: err}
		}
		r.sleep(r.unloadPoll)
	}
}

// call runs one program under the per-call timeout and returns its standard output.
// A program that answers after the timeout returns an error.
func (r *Runner) call(ctx context.Context, name string, args ...string) ([]byte, error) {
	output, _, err := r.callCapturing(ctx, name, args...)
	return output, err
}

// callCapturing runs one program under the per-call timeout and returns its standard output and standard error.
// Standard error is returned whether the program fails or not, since a program may say there what it could not do.
// A program that answers after the timeout returns an error.
func (r *Runner) callCapturing(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, r.callTimeout)
	defer cancel()
	output, stderr, err := r.exec(callCtx, name, args...)
	if ctxErr := callCtx.Err(); ctxErr != nil {
		err = ctxErr
	}
	if err != nil {
		return nil, stderr, fmt.Errorf("kwinplace: %s %s: %w", name, strings.Join(args, " "), err)
	}
	return output, stderr, nil
}

// acquireWithin takes the lock at path, waiting at most bound and no longer than ctx lasts.
// It reports false when the bound passes first.
// A lock acquired after the wait was given up is released at once.
func acquireWithin(ctx context.Context, path string, bound time.Duration, acquire func(string) (*lock.FileLock, error)) (*lock.FileLock, bool, error) {
	type result struct {
		held *lock.FileLock
		err  error
	}
	results := make(chan result)
	abandoned := make(chan struct{})
	go func() {
		held, err := acquire(path)
		select {
		case results <- result{held, err}:
		case <-abandoned:
			if err == nil {
				if err := held.Release(); err != nil {
					logger.Warn("kwinplace: abandoned lock not released", "path", path, "error", err)
				}
			}
		}
	}()

	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case got := <-results:
		if got.err != nil {
			return nil, false, got.err
		}
		return got.held, true, nil
	case <-timer.C:
		close(abandoned)
		return nil, false, nil
	case <-ctx.Done():
		close(abandoned)
		return nil, false, ctx.Err()
	}
}
