// shellnudge.go holds the shell nudge of a waiting run:
// the line that tells an agent its turn ended while background shells still run, its queueing and its send.

package shuttleengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// queueShellNudge queues the line naming each shell of the waiting turn end that no sent nudge has named.
// It queues nothing when every shell was named before,
// so an agent that ends its turn again over the same shell is not told twice.
// A shell counts as named once its nudge line has been sent.
func (run *Run) queueShellNudge() {
	var ids, labels []string
	for _, task := range run.waitingTasks {
		if run.nudgedShells[task.ID] {
			continue
		}
		ids = append(ids, task.ID)
		labels = append(labels, delimitedAgentText(task.Label))
	}
	if len(labels) > 0 {
		run.shellNudge, run.shellNudgeIDs = shellNudgeText(labels), ids
	}
}

// shellNudgeText returns the one line that tells an agent its turn ended while background shells still run.
// The agent never read those shells' results,
// and the line names each shell by its delimited label.
func shellNudgeText(labels []string) string {
	return "[lym] Your turn ended while these background shells still run: " + strings.Join(labels, ", ") +
		". The run does not count as done while one runs: wait for each to finish, read its result and act on it before you end your turn."
}

// sendShellNudge types the queued shell nudge into the run's pane through the gated send, then clears it.
// It marks the shells the nudge named once the send succeeds.
// While a pause covers the run, it drops the line unsent.
// A failed send is logged at Info and not retried in place.
// The shell's completion still starts the session's next turn.
// A dropped or failed line leaves its shells unnamed, so the next waiting turn end over them queues it again.
func (run *Run) sendShellNudge() {
	text, ids := run.shellNudge, run.shellNudgeIDs
	if text == "" {
		return
	}
	run.shellNudge, run.shellNudgeIDs = "", nil
	if run.covered {
		logger.Info("shuttle: shell nudge dropped under a pause", "strandGUID", run.state.StrandGUID)
		return
	}
	if err := run.sendWithin(text); err != nil {
		logger.Info("shuttle: shell nudge not sent", "strandGUID", run.state.StrandGUID, "error", err)
		return
	}
	if run.nudgedShells == nil {
		run.nudgedShells = map[string]bool{}
	}
	for _, id := range ids {
		run.nudgedShells[id] = true
	}
	logger.Info("shuttle: told the agent to read the background shells its turn end left running", "strandGUID", run.state.StrandGUID)
}
