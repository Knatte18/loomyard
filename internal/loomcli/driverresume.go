// driverresume.go implements the resume of a parked loom driver.
// It types the one resume line into the driver's pane instead of spawning a fresh driver.

package loomcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// driverResumeSendAttempts and driverResumeSendInterval bound the wait for a parked driver's pane to be ready for input.
// The bound applies when the engine has no idle reading.
// Against Claude, the send's own shuttle.send_ready_timeout_s window bounds that wait instead.
// The attempt count is the cap rather than elapsed time, so a fake wait in a test cannot loop forever.
const (
	driverResumeSendAttempts = 20
	driverResumeSendInterval = 3 * time.Second
)

// resumeReportPath returns the stop-report path that the current park's resume line asks the driver to write.
// It records the path in the resume-report file beside the park marker.
// A park is identified by the marker's content, which is the stop report the driver parked on.
// Every call against the same park returns the same path,
// and a park with different marker content gets a fresh one.
func (c *loomCLI) resumeReportPath(runID string) (string, error) {
	markerContent, err := os.ReadFile(shedrun.ParkMarker(c.location, runID))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	park := strings.TrimSpace(string(markerContent))
	resumeReport := shedrun.ResumeReport(c.location, runID)
	stored, err := os.ReadFile(resumeReport)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if storedPark, storedPath, ok := strings.Cut(string(stored), "\n"); ok && storedPark == park {
		if storedPath = strings.TrimSpace(storedPath); storedPath != "" {
			return storedPath, nil
		}
	}
	reportPath := driverReportPath(c.location, runID, time.Now, newDriverReportRand())
	if err := os.MkdirAll(filepath.Dir(reportPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(resumeReport, []byte(park+"\n"+reportPath+"\n"), 0o644); err != nil {
		return "", err
	}
	return reportPath, nil
}

// driverBusyMessage returns the refusal message for a resume line that a busy driver pane would not take.
// err carries the reason, which quotes the draft.
// The message adds the way forward, naming retry, the calling verb.
func driverBusyMessage(err error, retry string) string {
	return err.Error() + `; clear or send the draft in the driver's pane, then run "` + retry + `" again, or run "lym batten run <slug>" from the prime`
}

// pausedPaneError is the refusal of a resume line that a pause kept out of the driver's pane.
// Its text carries the way forward for the verb's own retry.
// The send's error stays in the chain for a caller that tells refusals apart.
type pausedPaneError struct {
	refusal error
	sendErr error
}

// Error implements error.
func (e *pausedPaneError) Error() string {
	return "loom: the driver's pane is held by a pause: " + e.refusal.Error()
}

// Unwrap returns both wrapped errors for errors.Is and errors.As.
func (e *pausedPaneError) Unwrap() []error {
	return []error{e.refusal, e.sendErr}
}

// resumeParkedDriver resumes the live, parked driver strand guid by typing the resume line into its pane.
// It then removes the park marker and the resume-report file.
//
// Only a not-ready pane (shuttleengine.ErrPaneNotReady), which an engine without the idle reading refuses at once,
// is waited on and retried.
// Against Claude, a busy or not-ready pane is waited on within one send,
// which then fails with shuttleengine.ErrSessionBusy and is not retried.
// That error is returned wrapped with its kind intact and without the "may have resumed" advice.
// Nothing was typed, so its refusal kind is shedrun.StartDriverBusyKind.
// No other send error is retried: a "never appeared" verification failure can follow a delivery the pane hid,
// so re-sending could type the line into the driver twice.
// A send a pause covers (shuttleengine.ErrPaused) is not retried either.
// It is refused with the pause's way forward, which names the resume that lifts it and then retry.
// That refusal still wraps shuttleengine.ErrPaused, which gives it its envelope kind.
// A failure leaves the marker in place, and its message names retry, the calling verb, as the way to try again.
// It returns the path of the stop report the driver is asked to write.
func (c *loomCLI) resumeParkedDriver(guid, retry string) (string, error) {
	runID := shedrun.ResolveRunID(c.location, c.runID)
	reportPath, err := c.resumeReportPath(runID)
	if err != nil {
		return "", err
	}
	line := driverResumeLine(runID, reportPath)

	var sendErr error
	attempts := 0
	for attempts < driverResumeSendAttempts {
		if attempts > 0 && c.driverResumeWait != nil {
			c.driverResumeWait()
		}
		attempts++
		sendErr = c.driverSender.SendDriver(guid, line)
		logger.Info("loom: resume line send attempt", "guid", guid, "attempt", attempts, "err", sendErr)
		if sendErr == nil || !errors.Is(sendErr, shuttleengine.ErrPaneNotReady) {
			break
		}
	}
	if sendErr != nil {
		logger.Warn("loom: could not resume the parked driver", "guid", guid, "attempts", attempts, "err", sendErr)
		var paused *shuttleengine.PausedError
		if errors.As(sendErr, &paused) {
			return "", &pausedPaneError{
				refusal: pauserecord.CoveredError(paused.Entry, paused.Slug, fmt.Sprintf("run %q again", retry)),
				sendErr: sendErr,
			}
		}
		if errors.Is(sendErr, shuttleengine.ErrSessionBusy) {
			return "", fmt.Errorf("loom: the driver's pane did not take the resume line: %w", sendErr)
		}
		return "", fmt.Errorf("loom: could not deliver the resume line to the driver after %d attempt(s): %w; the driver may have resumed on its own (a re-step it starts itself removes the park marker), so check the run's status with \"lym loom status\", and run \"%s\" again if it is still halted", attempts, sendErr, retry)
	}

	if err := os.Remove(shedrun.ParkMarker(c.location, runID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.Remove(shedrun.ResumeReport(c.location, runID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	logger.Info("loom: resumed the parked driver", "guid", guid, "report", reportPath)
	return reportPath, nil
}
