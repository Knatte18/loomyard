// claim.go settles a removed pair's board entry:
// a landed run's entry, or a review pair's whose subject is gone, is marked done,
// and an abandoned run's claim is cleared.

package pairteardown

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// claimSettlement is what the teardown does to the board entry of a removed pair.
type claimSettlement string

const (
	// claimKeep writes nothing.
	claimKeep claimSettlement = "keep"
	// claimDone marks the entry done.
	claimDone claimSettlement = "done"
	// claimClear clears the entry's status.
	claimClear claimSettlement = "clear"
	// claimHeld writes nothing and warns: batten's run for the slug is still running.
	claimHeld claimSettlement = "held"
	// claimHeldGone writes nothing and warns: batten's run reads running, but no registered batten process is alive.
	claimHeldGone claimSettlement = "held-gone"
)

// settleClaim decides the settlement of a board entry with the given status.
// An entry with no status, a done status or a status that is not a run status is kept.
// A landed run is done.
// Otherwise a run batten never seeded, or one batten halted, is cleared;
// a run batten finished is done;
// a running one is held while a registered batten process is alive, and held with a gone-process warning when none is.
func settleClaim(status *string, landed, battenSeeded bool, battenState string, battenAlive bool) claimSettlement {
	if !boardengine.IsRunStatus(status) {
		return claimKeep
	}
	if landed {
		return claimDone
	}
	if !battenSeeded {
		return claimClear
	}
	switch shedengine.State(battenState) {
	case shedengine.StatePaused, shedengine.StateBlocked, shedengine.StateFailed, shedengine.StateAwaiting:
		return claimClear
	case shedengine.StateDone:
		return claimDone
	case shedengine.StateRunning:
		if !battenAlive {
			return claimHeldGone
		}
		return claimHeld
	}
	return claimKeep
}

// settleBoardClaim settles the removed pair's board entry once its removal succeeded.
// A cleared claim is written as the draft status, so the task is not started again until it is released.
// A board or status read failure warns and writes nothing, and a failed write warns.
func (t *Teardown) settleBoardClaim(slug string, landed bool) {
	status, found, err := t.readClaim(slug)
	if err != nil {
		logger.Warn("pairteardown: could not read the board entry, so its claim is left alone", "slug", slug, "cause", err)
		return
	}
	facts := claimFacts{found: found, status: status, landed: landed}
	outcome := chooseClaimWrite(facts)
	if outcome == claimOutcomeReadBatten {
		facts.seeded, facts.battenState, err = t.battenRun(slug)
		if err != nil {
			logger.Warn("pairteardown: could not read batten's run, so the board claim is left alone", "slug", slug, "cause", err)
			return
		}
		facts.battenRead = true
		outcome = chooseClaimWrite(facts)
	}
	if outcome == claimOutcomeReadAlive {
		facts.battenAlive, err = t.battenAlive(slug)
		if err != nil {
			logger.Warn("pairteardown: could not read the registered batten processes, so the board claim is left alone", "slug", slug, "cause", err)
			return
		}
		facts.aliveRead = true
		outcome = chooseClaimWrite(facts)
	}

	var settled *string
	switch outcome {
	case claimOutcomeNothing:
		return
	case claimOutcomeWarnHeldGone:
		logger.Warn("pairteardown: batten's run for the slug reads running but its process is gone, so the board claim is kept", "slug", slug,
			"wayForward", fmt.Sprintf("check it with `lym batten status %s`, and end the run and release the claim with `lym batten cancel %s`", slug, slug))
		return
	case claimOutcomeWarnHeld:
		logger.Warn("pairteardown: batten's run for the slug is still running, so the board claim is kept", "slug", slug,
			"wayForward", fmt.Sprintf("check it with `lym batten status %s`, and turn a running run into an abandon with `lym batten pause %s`", slug, slug))
		return
	case claimOutcomeWriteDone:
		done := "done"
		settled = &done
	case claimOutcomeWriteDraft:
		draft := boardengine.StatusDraft
		settled = &draft
	}
	if err := t.writeClaim(slug, settled); err != nil {
		logger.Warn("pairteardown: could not settle the board claim", "slug", slug, "cause", err)
	}
}

// childLanded reports whether the task worktree's run finished a Finalize.
func (t *Teardown) childLanded(slug string) (bool, error) {
	task, err := t.taskLocation(slug)
	if err != nil {
		return false, err
	}
	return finalizeDone(task)
}

// finalizeDone reports whether the run of the worktree at task finished a Finalize:
// its status history holds a Finalize with outcome Done.
// A worktree with no status file has not finished one.
func finalizeDone(task *lymcwd.Location) (bool, error) {
	status, found, err := readStatus(shedrun.StatusFile(task, shedrun.SelfRunID), shedrun.StatusLock(task, shedrun.SelfRunID))
	if err != nil || !found {
		return false, err
	}
	for _, entry := range status.History {
		if entry.Producer == loomshed.NameFinalize && entry.Outcome == shedengine.Done {
			return true, nil
		}
	}
	return false, nil
}

// battenRunState reports whether batten seeded a run for the slug on the prime, and the state its status file records.
// A seeded run with no status file has an empty state.
func (t *Teardown) battenRunState(slug string) (seeded bool, state string, err error) {
	_, seeded, err = shedrun.ReadSeed(t.prime, slug)
	if err != nil || !seeded {
		return false, "", err
	}
	status, found, err := readStatus(shedrun.StatusFile(t.prime, slug), shedrun.StatusLock(t.prime, slug))
	if err != nil || !found {
		return true, "", err
	}
	return true, string(status.State), nil
}

// readStatus reads the shed status file at path under its lock;
// found is false when the file is absent, which includes a run directory that was never created.
func readStatus(path, lockPath string) (shedengine.Status, bool, error) {
	status, found, err := state.ReadJSON[shedengine.Status](path, lockPath)
	if errors.Is(err, fs.ErrNotExist) {
		return shedengine.Status{}, false, nil
	}
	return status, found, err
}

// readBoardClaim reads the status of the slug's board entry through the hub's board.
func (t *Teardown) readBoardClaim(slug string) (status *string, found bool, err error) {
	board, err := boardengine.OpenHub(t.prime.HubPath)
	if err != nil {
		return nil, false, err
	}
	task, found, err := board.GetTask(slug)
	if err != nil || !found {
		return nil, false, err
	}
	return task.Status, true, nil
}

// writeBoardClaim sets the status of the slug's board entry, or clears it with a nil status.
func (t *Teardown) writeBoardClaim(slug string, status *string) error {
	board, err := boardengine.OpenHub(t.prime.HubPath)
	if err != nil {
		return err
	}
	return board.SetStatus(slug, status)
}
