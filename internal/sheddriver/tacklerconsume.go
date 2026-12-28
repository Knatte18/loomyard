// tacklerconsume.go consumes a tackler's resume verdict to re-launch a run.

package sheddriver

import (
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// ConsumeTacklerAttempt applies the tackler attempt held in attemptDir to the run base addresses.
// The attempt must hold a validated resume no earlier call applied.
func ConsumeTacklerAttempt(attemptDir string, base shedengine.RelaunchRequest) error {
	return RelaunchOnAttempt(ResumeAttempt{
		Role:       TacklerRole,
		Dir:        attemptDir,
		WayForward: "way forward: act on the refused stop as a new stop, or report it in the stop report and the run's parent decides",
	}, base)
}
