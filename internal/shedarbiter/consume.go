// consume.go consumes an arbiter's resume verdict on a re-launch that names its attempt.

package shedarbiter

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// ConsumeAttempt applies the arbiter attempt held in attemptDir to the run base addresses.
// The attempt must hold a validated resume no earlier call applied.
// Its refusals quote the path of the agent's verdict file for the run's parent.
func ConsumeAttempt(attemptDir string, base shedengine.RelaunchRequest) error {
	return sheddriver.RelaunchOnAttempt(sheddriver.ResumeAttempt{
		Role:       loomengine.ArbiterRole,
		Dir:        attemptDir,
		WayForward: fmt.Sprintf("way forward: report the stop to the run's parent in the stop report, quoting the verdict at %s, and the parent decides", sheddriver.AttemptVerdictPath(attemptDir)),
	}, base)
}
