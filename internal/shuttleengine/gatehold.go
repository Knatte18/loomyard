// gatehold.go keeps a gated run's writer from taking a line typed from outside while one of its gate entries runs.
// An entry may hand its failure to a cold fixer working in the writer's worktree,
// and a line typed into the writer then would start a turn beside the fixer's.
// The gate hold file in the run directory names the process evaluating the entry;
// the runner's idle probe and Send read a file whose process is alive as a busy session.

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

// gateHoldReason is the reason the idle probe and Send give for a session the gate hold covers.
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
// Wait also calls it on entry, so a hold a crashed step left behind is gone at the next touch.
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
