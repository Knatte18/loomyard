// atquestion.go reads whether the agents of a pair's task worktree are all idle at a question, from their session states.

package pairteardown

import (
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// agentsAtQuestion reports whether the present task worktree's agents are idle at a question.
// A worktree, config or run record that cannot be read reads false with a Warn, so the pair is still waited for.
func (t *Teardown) agentsAtQuestion(slug string) bool {
	readings, err := t.sessionReadings(slug)
	if err != nil {
		logger.Warn("pairteardown: could not read the pair's agent sessions, so none is read as idle at a question", "slug", slug, "cause", err)
		return false
	}
	return allAtQuestion(readings)
}

// sessionReadings returns the session state of each running agent run of the present task worktree.
func (t *Teardown) sessionReadings(slug string) ([]shuttleengine.RunSessionState, error) {
	task, err := t.taskLocation(slug)
	if err != nil {
		return nil, err
	}
	configDirs := fabricengine.ConfigDirs(task)
	config, err := shuttleengine.LoadConfig(configDirs, "shuttle")
	if err != nil {
		return nil, err
	}
	engines, err := shuttleengines.New(config, configDirs)
	if err != nil {
		return nil, err
	}
	return shuttleengine.ReadSessionStates(config, task.AnchorPath(), engines, time.Now())
}

// allAtQuestion reports whether at least one session is idle at a question and no other one is working.
// A session is at a question when it asks one or its turn ended without the run's output files.
// The latter is how an agent with no dialog to open puts its question.
// Another session is not working when it is dead.
// Neither is the loom driver when it has parked or only waits on background work, such as its step loop.
func allAtQuestion(readings []shuttleengine.RunSessionState) bool {
	asking := false
	for _, reading := range readings {
		state := reading.State
		driverWaits := loomengine.IsDriverStrand(reading.StrandName) &&
			(state.Name == shuttleengine.SessionIdleDone || (state.Name == shuttleengine.SessionBusy && state.Cause == shuttleengine.SessionCauseBackground))
		switch {
		case state.Name == shuttleengine.SessionDead, driverWaits:
		case state.Name == shuttleengine.SessionAsking,
			state.Name == shuttleengine.SessionIdleStalled && state.Cause == shuttleengine.SessionCauseNoOutput:
			asking = true
		default:
			return false
		}
	}
	return asking
}
