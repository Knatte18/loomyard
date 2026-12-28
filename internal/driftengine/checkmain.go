// checkmain.go holds the precondition a main drift capture must meet: the status row, HEAD and a clean tracked tree.

package driftengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// The rows a main capture is admitted at.
const (
	captureRowBaseline = "Drift-Baseline"
	captureRowAwait    = "Drift-Await"
	// captureRowDependencyAwait takes the capture again on the tree its merge of the parent left.
	captureRowDependencyAwait = "Dependency-Await"
)

// isCaptureRow reports whether row takes a main capture of its own: Drift-Baseline or Dependency-Await.
func isCaptureRow(row string) bool {
	return row == captureRowBaseline || row == captureRowDependencyAwait
}

// CheckMainCapture returns nil when a main capture may start and an error when it may not.
// The status's current row must be Drift-Baseline or Dependency-Await, or Drift-Await while the status is blocked.
// HEAD must equal the branch point,
// and the tracked tree must be clean.
// A blocked status at Drift-Baseline or Dependency-Await is admitted only when its error opens with CaptureHaltPrefix.
func CheckMainCapture(status shedengine.Status, head, branchPoint string, dirty []string) error {
	atCaptureRow := isCaptureRow(status.CurrentProducer)
	atAwaitHalt := status.CurrentProducer == captureRowAwait && status.State == shedengine.StateBlocked
	atCaptureRowHalt := atCaptureRow && status.State == shedengine.StateBlocked

	switch {
	case atCaptureRowHalt && !strings.HasPrefix(status.Error, CaptureHaltPrefix):
		return fmt.Errorf("drift capture refused: %s is blocked on something other than a capture halt; way forward: resolve the halt lym loom status shows, then lym loom resume", status.CurrentProducer)
	case !atCaptureRow && !atAwaitHalt:
		return fmt.Errorf("drift capture refused: the run is at %s (%s), and a main capture runs only at %s, at %s or at a %s halt; way forward: run lym drift capture at a %s halt or at a %s or %s capture halt, which lym loom status shows", orNone(status.CurrentProducer), status.State, captureRowBaseline, captureRowDependencyAwait, captureRowAwait, captureRowAwait, captureRowBaseline, captureRowDependencyAwait)
	}

	if head != branchPoint {
		return fmt.Errorf("drift capture refused: HEAD %s is not the branch point %s, so the capture would not record the task's start; way forward: lym drift defer, then lym loom resume", head, branchPoint)
	}

	if len(dirty) > 0 {
		next := "lym loom resume, which captures again"
		if atAwaitHalt {
			next = "lym drift capture again at the " + captureRowAwait + " halt, which a paused run reaches with lym loom resume, then lym loom resume, since the resumed " + captureRowAwait + " only reads the records"
		}
		return fmt.Errorf("drift capture refused: the tracked tree is dirty (%s); way forward: restore those paths to HEAD or stash them (committing them would move HEAD off the branch point), then %s; or lym drift defer, then lym loom resume", strings.Join(dirty, ", "), next)
	}
	return nil
}

// checkStartedCapture returns nil when a main capture that has started may run its command, and an error when it may not.
// It admits what a new capture is admitted at, and also a Drift-Await that is running or paused:
// a run resumed while the capture was queued for its gate slot waits there for it,
// and a pause during that wait leaves the run there.
func checkStartedCapture(status shedengine.Status, head, branchPoint string, dirty []string) error {
	resumed := status.State == shedengine.StateRunning || status.State == shedengine.StatePaused
	if status.CurrentProducer == captureRowAwait && resumed {
		status.State = shedengine.StateBlocked
	}
	return CheckMainCapture(status, head, branchPoint, dirty)
}

// orNone returns row, or "no row" when it is empty.
func orNone(row string) string {
	if row == "" {
		return "no row"
	}
	return row
}
