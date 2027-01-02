// startup.go waits for a started run's provider to become ready, and tears down a start whose provider never does.

package shuttleengine

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/reedengine"
)

// ErrNotStarted reports that a run's provider never became ready inside its startup window.
// It also reports a provider that never took its first input.
// A gated start wraps it after tearing the strand down.
var ErrNotStarted = errors.New("shuttle: the provider never became ready")

// startupTickCap returns the maximum number of liveness ticks for a startup window of startupTimeout.
// The interval is the startup probe's base interval, which is also its shortest sleep.
// The cap is the ceiling of startupTimeout/interval, plus 1, plus maxStatusRetries.
//
// The count is the attempt bound that the Live-Substrate Spawn Observability retry clause requires.
// It also ends the ticks when the clock never advances.
// The maxStatusRetries slack keeps tolerated status errors from using up the ticks the window needs.
//
// A negative startupTimeout counts as 0 before the division, so the cap is never below 1 + maxStatusRetries.
func startupTickCap(startupTimeout, interval time.Duration) int {
	if startupTimeout < 0 {
		startupTimeout = 0
	}
	ticks := int(math.Ceil(float64(startupTimeout) / float64(interval)))
	return ticks + 1 + maxStatusRetries
}

// awaitStartup blocks until the provider reaches StartupReady or the startup window closes.
//
// Its answer is that the provider's input TUI is on screen, with any recognized one-time gate dismissed.
// It never says that the provider read its prompt.
// A ready-then-idle session still reads as ready, and that residual is left to the caller's outer watch budget.
//
// It returns (Result{}, nil) when the handle may be issued.
// That holds when StartupReady was reached, or when the run's file contract is already satisfied.
// On StartupReady, Started is persisted to run.json, so a later Attach skips the startup probe.
// It returns (result, err) when the pane died, the startup window closed, or the run's own deadline arrived first.
// The error wraps ErrNotStarted, and the Outcome is died or timeout.
// Each of these cases tears the start down first.
// The same teardown and a died Result follow when the liveness check fails maxStatusRetries times in a row.
// That holds only while the file contract is unsatisfied,
// and the error then wraps ErrNotStarted beside the mechanism failure's own sentinel.
//
// The window is the shorter of shuttle.startup_timeout_s and the time left until run.deadline, floored at 0.
// A run.Timeout shorter than shuttle.startup_timeout_s still expires on schedule.
// It expires as OutcomeTimeout rather than OutcomeDied.
// A caller can then tell a working run from one that never started.
// That holds when the run's own deadline, not the startup window, is what ran out.
// A shuttle.startup_timeout_s of 0 has no floor: the probe answers on its first tick unless the TUI is already ready.
//
// Every negative answer honors the Completion Signal Invariant.
//
// With eventsProof unset the probe never starts a run on its events file.
// So a launch that keeps the file of an earlier session starts on its pane capture alone.
//
// Manual live-substrate verification recipe: docs/reference/claude-trust-dialog-repro.md.
func (run *Run) awaitStartup(eventsProof bool) (Result, error) {
	cfg := run.runner.cfg
	base := pollInterval(cfg)
	ceiling := dismissalGap(cfg)
	startupTimeout := time.Duration(cfg.StartupTimeoutS) * time.Second
	startupDeadline := run.clock.Now().Add(startupTimeout)

	window := startupTimeout
	if untilDeadline := run.deadline.Sub(run.clock.Now()); untilDeadline < window {
		window = untilDeadline
	}
	if window < 0 {
		window = 0
	}
	maxTicks := startupTickCap(window, base)

	sleep := base
	previousCapture := ""
	started := false
	run.sessionLiveness = sessionLivenessState{}
	statusFailures := 0
	for tick := 0; tick < maxTicks; tick++ {
		outcome, err := run.checkLivenessTick(&started, startupDeadline, eventsProof)
		if err != nil {
			statusFailures++
			if statusFailures >= maxStatusRetries {
				if allOutputFilesExist(run.spec.OutputFiles) {
					return Result{}, nil
				}
				switch {
				case errors.Is(err, errStrandNotTracked):
					return run.abandonStartup(OutcomeDied, fmt.Errorf("shuttle: startup: reed did not track strand %q on %d consecutive liveness checks (run dir %s): %w", run.record().StrandGUID, maxStatusRetries, run.runDir, err))
				case errors.Is(err, errStrandPaneBindingCleared):
					return run.abandonStartup(OutcomeDied, fmt.Errorf("shuttle: startup: reed held no pane binding for strand %q on %d consecutive liveness checks (run dir %s): %w", run.record().StrandGUID, maxStatusRetries, run.runDir, err))
				default:
					return run.abandonStartup(OutcomeDied, fmt.Errorf("shuttle: startup: reed status failed %d times consecutively for strand %q (run dir %s): %w", maxStatusRetries, run.record().StrandGUID, run.runDir, err))
				}
			}
		} else {
			statusFailures = 0
			if started || outcome == OutcomeDone {
				return Result{}, nil
			}
			if outcome == OutcomeDied {
				return run.abandonStartup(OutcomeDied, nil)
			}
		}

		if run.clock.Now().After(run.deadline) {
			if run.classifyDeadlineExpiry(OutcomeTimeout) == OutcomeDone {
				return Result{}, nil
			}
			return run.abandonStartup(OutcomeTimeout, nil)
		}

		if tick > 0 {
			if run.lastStartupCapture != previousCapture {
				sleep = base
			} else {
				sleep = min(2*sleep, ceiling)
			}
		}
		previousCapture = run.lastStartupCapture
		run.clock.Sleep(sleep)
	}

	if allOutputFilesExist(run.spec.OutputFiles) {
		return Result{}, nil
	}
	return run.abandonStartup(OutcomeDied, nil)
}

// abandonStartup tears down a start whose provider never became ready or never took its first input.
// It finalizes the run's Outcome and removes the strand, keeping the run directory and last pane capture.
// cause is nil when the provider never reached StartupReady inside its window.
// Otherwise cause is the error that ended the start, and the returned error wraps it beside ErrNotStarted.
// outcome is never OutcomeDone here.
//
// The last capture is the startup probe's, or the pane at a failed prompt delivery,
// and it is saved to startupCaptureFileName.
// Spec.KeepPane does not apply here, since a provider that never came up leaves no pane worth keeping.
// The run directory stays, so the capture file, prompt.md, settings.json and events.jsonl stay findable.
// The Warn names the run dir, strand guid and outcome, as the Live-Substrate Spawn Observability invariant requires.
//
// The returned error wraps ErrNotStarted; a setup screen's error leads with that screen and the engine's way forward.
// It names the run dir, the strand guid, the outcome, whether the capture was saved, and whether the strand was removed.
// When removal failed, the error carries the removal's own error text and an operator remedy:
// a strand that abandonStartup could not remove is the one residual an operator must clear by hand.
//
// When cause is nil and the run never started, it also names a missing session-start line the last probe recorded.
// The error ends with the last startup capture's excerpt under three conditions.
// The cause is nil.
// The provider never reached StartupReady (run.record().Started is false).
// A startup capture was recorded.
// Other teardowns leave the excerpt out, since their cause already carries a screen or a mechanism failure.
// A pane that died after it was ready has the ready screen as its last capture.
func (run *Run) abandonStartup(outcome Outcome, cause error) (Result, error) {
	captureNote := "no pane capture was saved"
	if run.lastStartupCapture != "" {
		capturePath := filepath.Join(run.runDir, startupCaptureFileName)
		if err := os.WriteFile(capturePath, []byte(run.lastStartupCapture), 0o644); err != nil {
			logger.Warn("shuttle: startup: save last pane capture failed (non-fatal)", "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "error", err)
		} else {
			captureNote = fmt.Sprintf("the last pane capture was saved to %s", startupCaptureFileName)
		}
	}

	var rerr error
	result, _ := run.finalizeRemovingStrand(outcome, func() { rerr = run.removeStartupStrand() })

	removeNote := "the strand was removed"
	if rerr != nil {
		logger.Warn("shuttle: startup: remove strand after not-ready teardown failed", "strandGUID", run.record().StrandGUID, "attempts", startupRemoveAttempts, "error", rerr)
		removeNote = fmt.Sprintf("the strand could NOT be removed after %d attempts (%v); remove it by hand (\"lym reed status\" / \"lym reed remove\")", startupRemoveAttempts, rerr)
	} else {
		run.startupStrandRemoved = true
	}

	format := "shuttle: start: %w — run dir %s, strand %q, outcome %q; %s; %s"
	args := []any{run.notStartedError(cause), run.runDir, run.record().StrandGUID, string(outcome), captureNote, removeNote}
	if cause == nil {
		logger.Warn("shuttle: provider never became ready; strand torn down", "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "outcome", string(outcome))
	} else {
		logger.Warn("shuttle: start failed before the provider took its first input; strand torn down", "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "outcome", string(outcome), "cause", cause)
		format += ": %w"
		args = append(args, cause)
	}
	if cause == nil && !run.record().Started && run.startupHookReason != "" {
		format += "; %s"
		args = append(args, run.startupHookReason)
	}
	if cause == nil && !run.record().Started && run.lastStartupCapture != "" {
		format += ". %s"
		args = append(args, startupCaptureExcerpt(run.lastStartupCapture))
	}

	return result, fmt.Errorf(format, args...)
}

const (
	// startupRemoveAttempts is how many times the startup teardown tries to remove the run's strand in all.
	startupRemoveAttempts = 3
	// startupRemoveFirstDelay is the run-clock wait before the teardown's first removal retry; each later wait doubles it.
	startupRemoveFirstDelay = time.Second
)

// removeStartupStrand removes the run's strand, retrying a failed removal a bounded number of times.
// A strand reed no longer knows counts as removed, since a pane line that ends its own strand may get there first.
func (run *Run) removeStartupStrand() error {
	delay := startupRemoveFirstDelay
	for attempt := 1; ; attempt++ {
		_, err := run.runner.reed.RemoveStrand(run.record().StrandGUID, false, "the start of its run failed and was torn down")
		if errors.Is(err, reedengine.ErrUnknownStrand) {
			return nil
		}
		if err == nil || attempt == startupRemoveAttempts {
			return err
		}
		logger.Warn("shuttle: startup: remove strand failed, retrying", "strandGUID", run.record().StrandGUID, "attempt", attempt, "delay", delay, "error", err)
		run.clock.Sleep(delay)
		delay *= 2
	}
}

// startupCaptureExcerpt returns an excerpt of capture's non-blank lines, each block under its own heading.
// A capture no longer than one pane tail is shown whole as the last lines.
// A longer one shows its first lines, up to one tail of them and none the last lines repeat.
// It then shows one tail of last lines.
// The first lines keep the first error line of a launch that scrolled away.
func startupCaptureExcerpt(capture string) string {
	lines := nonBlankLines(capture)
	if len(lines) <= paneTailLines {
		return "The pane's last lines:\n" + strings.Join(lines, "\n")
	}
	head := lines[:min(paneTailLines, len(lines)-paneTailLines)]
	return "The pane's first lines:\n" + strings.Join(head, "\n") + "\nThe pane's last lines:\n" + strings.Join(lines[len(lines)-paneTailLines:], "\n")
}
