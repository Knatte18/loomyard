// finalize_handoff.go decides how a landed run hands its landing on:
// through the parent's push ledger, or by committing its records itself.
// It also holds the writes a landed run makes outside the parent branch.

package landingshed

import (
	"context"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/logger"
)

// landingHandOff is what a landed run writes so its landing reaches origin and its task is marked done.
type landingHandOff struct {
	// ledger records the landing in the parent's push ledger, whose pusher pushes it and writes the board's done.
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

// pushParent hands the push of the parent branch the merge just landed on to that parent's pusher, and reports Done,
// so no failed push fails a landing.
// It first reads whether another machine owns the run now, and one that does takes the run over and halts.
// It records landed as the landing's tip through `Deps.LandLocally`.
// landed is the parent's head after the parent-side merge, the run's landing commit on a pass whose merge commits.
// A non-nil headErr is the failed read of landed, which fails the call only when that seam is reached.
// It writes no board `done`, since that write is made once origin holds the landing.
// With no `Deps.LandLocally` or under `Deps.PushSkipped` it records no landing and commits the run's records;
// the latter also writes `done`.
// The hand-off is the same whether the landing went through a pull request merged on GitHub or not.
// The declared changes of local PATTERN entries are applied before the hand-off, so a re-stepped landing repeats them.
// On its Done return only, the run's queue entry is removed and a non-empty notice is queued through `Deps.Notify`;
// a failure of either is a logged warning that never changes the verdict.
func (fz *Finalize) pushParent(ctx context.Context, landed string, headErr error, notice string) *ending {
	handOff := decideHandOff(fz.deps.PushSkipped, fz.deps.LandLocally != nil)
	steps := landingcore.HandOffSteps(landingcore.HandOffFacts{Ledger: handOff.ledger, WritesDone: handOff.writesDone, QueueWired: fz.deps.Queue != nil})
	for _, step := range steps {
		switch step {
		case landingcore.HandOffStopIfHandedOver:
			if end := fz.handedOverStop(ctx); end != nil {
				return end
			}
		case landingcore.HandOffWriteIndexRow:
			// The row is written before the records commit that carries it to the run's records and its archive tag.
			if err := fz.writeIndexRow(); err != nil {
				return fz.keptRecordFailure(ctx, "write the index row", err)
			}
		case landingcore.HandOffApplyLocalPattern:
			notice = joinNotices(notice, fz.applyLocalPattern())
		case landingcore.HandOffPushRecords:
			if end := fz.pushRecords(); end != nil {
				return end
			}
		case landingcore.HandOffMarkDone:
			if err := fz.markTaskDone(); err != nil {
				return &ending{err: err}
			}
		case landingcore.HandOffReadHead:
			if headErr != nil {
				return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the head of parent branch %q: %w", finalizeName, fz.deps.ParentBranch, headErr))
			}
		case landingcore.HandOffLandLocally:
			if err := fz.deps.LandLocally(landed); err != nil {
				return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: record the landing on parent branch %q: %w", finalizeName, fz.deps.ParentBranch, err))
			}
		case landingcore.HandOffRemoveAttempts:
			// The landing is done, so a failed removal of the attempt record changes no verdict.
			if err := RemoveFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName)); err != nil {
				logger.Warn("landingshed: remove the fixer attempt record failed", "producer", finalizeName, "cause", err)
			}
		case landingcore.HandOffRemoveQueueEntry:
			if err := fz.deps.Queue.Remove(fz.deps.Slug); err != nil {
				logger.Warn("landingshed: remove the landing queue entry failed", "producer", finalizeName, "cause", err)
			}
		case landingcore.HandOffNotify:
			if notice != "" && fz.deps.Notify != nil {
				if err := fz.deps.Notify(notice); err != nil {
					logger.Warn("landingshed: queue config-change notice failed", "producer", finalizeName, "cause", err)
				}
			}
		}
	}
	return done()
}

// markTaskDone writes the task's board entry done for a landing with pushes off, which no later push follows.
// A failed write is returned, so the driver re-steps the landing and the write is made again.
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

// applyLocalPattern writes the task's declared changes of local PATTERN entries through `Deps.ApplyLocalPattern`.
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
	return strings.Join(strings.Fields(fmt.Sprintf("loom: task branch %q landed, but the changes of local PATTERN entries its decision record declares were not written: %v; way forward: write each declared entry with `lym heddle set`, or drop it with `lym heddle remove`", fz.deps.TaskBranch, err)), " ")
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
