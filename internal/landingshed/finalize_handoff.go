// finalize_handoff.go decides how a landed run hands its landing on:
// through the parent's push ledger, or by committing its records itself.
// It also holds the writes a landed run makes outside the parent branch.

package landingshed

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// landingHandOff is what a landed run writes so its landing reaches origin and its task is marked done.
type landingHandOff struct {
	// ledger records the landing in the parent's push ledger, so the push and the board's done follow from there.
	// Without it the run commits its records itself.
	ledger bool
	// writesDone has the run write the board's done itself.
	writesDone bool
}

// decideHandOff returns how a landed run hands its landing on.
// A hub with pushes skipped has no origin to push the landing to, so it records none:
// the run commits its records and writes the board's done itself.
// A run whose ledger seam is not wired commits its records and records no landing.
// Any other run records its landing in the ledger.
func decideHandOff(pushSkipped, ledgerWired bool) landingHandOff {
	return landingHandOff{ledger: ledgerWired && !pushSkipped, writesDone: pushSkipped}
}

// markTaskDone writes the task's board entry done for a landing with pushes off, which no later push follows.
func (fz *Finalize) markTaskDone() error {
	if fz.deps.MarkTaskDone == nil {
		return nil
	}
	if err := fz.deps.MarkTaskDone(); err != nil {
		return fmt.Errorf("landingshed: %s: mark the board task done: %w", finalizeName, err)
	}
	return nil
}

// pushRecords commits the run's status file and pushes nothing.
// It returns nil when the landing may go on.
func (fz *Finalize) pushRecords() *ending {
	if fz.deps.CommitStatus != nil {
		if err := fz.deps.CommitStatus(); err != nil {
			return &ending{err: fmt.Errorf("landingshed: %s: commit status file: %w", finalizeName, err)}
		}
	}
	return nil
}

// applyLocalPattern writes the task's declared changes of local PATTERN entries.
// The code has landed by then, so a failure changes no verdict:
// it is logged and returned as the one-line notice that tells the orchestrator to write the entries by hand.
// It returns "" when nothing failed.
func (fz *Finalize) applyLocalPattern() string {
	if fz.deps.ApplyLocalPattern == nil {
		return ""
	}
	err := fz.deps.ApplyLocalPattern()
	if err == nil {
		return ""
	}
	logger.Warn("landingshed: apply the declared local PATTERN changes failed", "producer", finalizeName, "cause", err)
	return strings.Join(strings.Fields(fmt.Sprintf("loom: task branch %q landed, but the changes of local PATTERN entries its decision record declares were not written: %v; way forward: for an entry heddle holds, write the declared rule line or make the declared background edit in its whole text as `lym heddle get` prints it, and store that whole text with `lym heddle set`; write an added entry whole with `lym heddle set`, and drop a removed one with `lym heddle remove`; a background that already holds an edit needs nothing, since a repeated landing reports a shortening edit this way", fz.deps.TaskBranch, err)), " ")
}

// joinNotices joins the notices that are not empty into one line.
func joinNotices(notices ...string) string {
	var held []string
	for _, notice := range notices {
		if notice != "" {
			held = append(held, notice)
		}
	}
	return strings.Join(held, "; also, ")
}
