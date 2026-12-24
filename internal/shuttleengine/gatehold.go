// gatehold.go keeps a gated run's writer from taking a line typed from outside while one of its gate entries runs.
// Such a line could start a turn beside that of a cold fixer the entry hands its failure to, in the writer's worktree.
// The gate hold file in the run directory names the evaluating process; while that process is alive, the session is busy.

package shuttleengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// gateHoldFileName is the gate hold file's name inside a per-run directory.
const gateHoldFileName = "gate-hold"

// gateHoldReason is the reason given for a session the gate hold covers.
const gateHoldReason = "the run's gate is evaluating the writer's output, a gate fixer included"

// gateHoldPath returns the gate hold file's path inside the run directory.
func (run *Run) gateHoldPath() string {
	return filepath.Join(run.runDir, gateHoldFileName)
}

// beginGateHold writes the gate hold file naming this process, logging a failure.
func (run *Run) beginGateHold() {
	if err := os.WriteFile(run.gateHoldPath(), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		logger.Warn("shuttle: could not write the gate hold, so a line from outside may reach the writer while its gate runs", "path", run.gateHoldPath(), "cause", err)
	}
}

// endGateHold removes the gate hold file, logging a failure.
// It also clears a hold a crashed step left behind.
func (run *Run) endGateHold() {
	if err := os.Remove(run.gateHoldPath()); err != nil && !os.IsNotExist(err) {
		logger.Warn("shuttle: could not remove the gate hold", "path", run.gateHoldPath(), "cause", err)
	}
}

// gateHoldRefusal returns the refusal of a send into strand guid while a gate hold in runDir stands, and nil otherwise.
func gateHoldRefusal(guid, runDir string) error {
	if runDir == "" || !gateHolds(runDir) {
		return nil
	}
	return &SessionBusyError{Reason: gateHoldReason, Err: fmt.Errorf("%w: strand %q: %s; retry once the gate has finished", ErrSessionBusy, guid, gateHoldReason)}
}

// gateHolds reports whether runDir holds a gate hold file whose process is alive.
// An absent, unreadable or stale file holds nothing, so a crashed gate never keeps the writer busy.
func gateHolds(runDir string) bool {
	data, err := os.ReadFile(filepath.Join(runDir, gateHoldFileName))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	return err == nil && isAlive(pid)
}
