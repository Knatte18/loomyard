// stuck.go reports the stuck verdicts of this package's producers, each to the log and to a one-line reason file.
// A failed producer step is logged at Warn, and an ordinary wait or move at Info.
// For Run-Shed the reason file is the only durable carrier of its reason.

package battenshed

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/logger"
)

// stuckFileSuffix is the fixed suffix every producer's reason file carries, joined onto the
// producer's own name.
const stuckFileSuffix = "-stuck.md"

// StuckReasonFile returns the path of the one-line reason file for producer under scratchDir.
func StuckReasonFile(scratchDir, producer string) string {
	return filepath.Join(scratchDir, producer+stuckFileSuffix)
}

// stuckMessage is the log line every stuck verdict carries, whatever its level.
const stuckMessage = "battenshed: producer stuck"

// reportStuck logs a structured warning and writes the one-line reason file, for a failed producer step.
// The warning carries a producer field and a reason field alongside fields' own key-value pairs.
func reportStuck(producer, reason, scratchDir string, fields ...any) {
	logFields := append([]any{"producer", producer, "reason", reason}, fields...)
	logger.Warn(stuckMessage, logFields...)
	writeStuckReason(producer, reason, scratchDir)
}

// reportWait logs a stuck verdict at Info and writes the one-line reason file,
// for an ordinary wait or move that is no failed step.
// Such a wait ends on a state change, or a requested pause.
func reportWait(producer, reason, scratchDir string, fields ...any) {
	logFields := append([]any{"producer", producer, "reason", reason}, fields...)
	logger.Info(stuckMessage, logFields...)
	writeStuckReason(producer, reason, scratchDir)
}

// writeStuckReason writes a one-line reason file at <scratchDir>/<producer>-stuck.md, overwritten each attempt.
//
// scratchDir need not exist yet.
// A failed create or write is only logged and never changes the caller's verdict:
// failing to record why something is stuck must not change whether it is stuck.
func writeStuckReason(producer, reason, scratchDir string) {
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		logger.Warn("battenshed: create scratch directory for stuck-reason file failed", "producer", producer, "scratchDir", scratchDir, "error", err)
		return
	}

	path := StuckReasonFile(scratchDir, producer)
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%s\n", reason)), 0o644); err != nil {
		logger.Warn("battenshed: write stuck-reason file failed", "producer", producer, "path", path, "error", err)
	}
}
