// holder.go records which process holds a target's pusher lock, and what that pusher says of itself.
// It lets a new pusher end a holder that stopped attempting and take the lock over.

package runpusher

import (
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// holderSuffix ends the name of the file that records the process holding a target's pusher lock.
	holderSuffix = ".holder.json"
	// stalledHolderGrace is how far an owed attempt may run past its latest due time before its lock holder reads as stalled.
	// A live pusher's attempt may first wait out the machine's wait on its host, which grows to half an hour, and then push.
	// It is also the least age of a stalled holder's lock, and a start's wait after a takeover that ended nothing.
	stalledHolderGrace = time.Hour
	// endedHolderReleaseWait bounds the wait for an ended holder's lock to come free.
	endedHolderReleaseWait = 5 * time.Second
)

// HolderState is what the pusher holding a target's lock records about itself, for a pusher that finds the lock held.
// The zero value is a holder that recorded nothing.
type HolderState struct {
	// Since is when the holder took the lock.
	Since time.Time
	// MarkWaitAt is when the holder began or last woke in its wait on the push-now mark, zero outside that wait.
	MarkWaitAt time.Time
}

// holderRecord names the process that holds a target's pusher lock, and holds its state.
// It stays on disk after the lock is released, so the process it names may be gone.
type holderRecord struct {
	PID int `json:"pid"`
	// StartTime tells the process from a later one under the same pid.
	StartTime  string    `json:"start_time,omitempty"`
	Since      time.Time `json:"since,omitzero"`
	MarkWaitAt time.Time `json:"mark_wait_at,omitzero"`
}

// holderPath returns the file that records the process holding the pusher lock of t.
func holderPath(t Target) string {
	return strings.TrimSuffix(LockPath(t), pusherLockSuffix) + holderSuffix
}

// readHolder reads the holder record of t, reporting false when there is none.
func readHolder(t Target) (holderRecord, bool, error) {
	path := holderPath(t)
	return state.ReadJSON[holderRecord](path, path+pusherLockSuffix)
}

// readHolderState reads what the holder of the pusher lock of t recorded about itself.
func readHolderState(t Target) (HolderState, error) {
	record, _, err := readHolder(t)
	return HolderState{Since: record.Since, MarkWaitAt: record.MarkWaitAt}, err
}

// lockAsHolder takes the pusher lock of t without waiting, and records this process as its holder once it has it.
// A holder record that cannot be written is logged and keeps the lock, since only a takeover reads it.
func lockAsHolder(t Target) (release func(), acquired bool, err error) {
	release, acquired, err = tryLock(LockPath(t))
	if err != nil || !acquired {
		return release, acquired, err
	}
	path := holderPath(t)
	startTime, _ := proc.StartTime(os.Getpid())
	record := holderRecord{PID: os.Getpid(), StartTime: startTime, Since: time.Now()}
	if err := state.WriteJSON(path, path+pusherLockSuffix, record); err != nil {
		logger.Warn("runpusher: the pusher lock's holder is not recorded", "target", ledgerKey(t), "error", err)
	}
	return release, true, nil
}

// recordMarkWait writes at into the holder record of t as when its holder last woke in its wait on the push-now mark.
// A zero at records that the holder left that wait.
// A failed write is logged, since the wait goes on either way.
func recordMarkWait(t Target, at time.Time) {
	path := holderPath(t)
	err := state.UpdateJSON(path, path+pusherLockSuffix, func(record holderRecord, _ bool) (holderRecord, error) {
		record.MarkWaitAt = at
		return record, nil
	})
	if err != nil {
		logger.Warn("runpusher: the pusher's wait on the push-now mark is not recorded", "target", ledgerKey(t), "error", err)
	}
}

// endHolder ends the stalled pusher holding the lock of t, and reports whether it ended a process.
// It ends the process the holder record names while that process still runs.
// With no such record, it ends each registered pusher of t that is old enough at now to be a stalled holder.
// Only a process registered under the hub's owner is ended.
// A holder registered nowhere, as one an operator started by hand, is left running and logged.
func endHolder(t Target, now time.Time) (ended bool, err error) {
	record, found, err := readHolder(t)
	if err != nil {
		return false, err
	}
	dir := fabriclayout.RunProcDir(t.Location.HubPath)
	var pids []int
	if startTime, running := proc.StartTime(record.PID); found && running && startTime == record.StartTime {
		pids = []int{record.PID}
	} else if pids, err = registeredPushers(dir, t, now.Add(-stalledHolderGrace)); err != nil {
		return false, err
	}
	for _, pid := range pids {
		processes, err := runproc.EndRecord(dir, runproc.HubOwner, pid, os.Getpid())
		ended = ended || len(processes) > 0
		if err != nil {
			return ended, err
		}
	}
	if !ended {
		logger.Warn("runpusher: the stalled pusher holding the lock cannot be ended, since neither its holder record "+
			"nor the process records name a process to end", "target", ledgerKey(t))
		return false, nil
	}
	// A process reads as gone once its main thread has exited, while its other threads may still hold the lock.
	held, free, err := lock.AcquireWriteLockWithin(LockPath(t), endedHolderReleaseWait)
	if err != nil || !free {
		return true, err
	}
	return true, held.Release()
}

// registeredPushers returns the pids of the pushers of t registered under the hub's owner in dir before cutoff.
func registeredPushers(dir string, t Target, cutoff time.Time) ([]int, error) {
	records, err := runproc.List(dir, runproc.HubOwner)
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, record := range records {
		if record.RegisteredAt.Before(cutoff) && servesTarget(record.Argv, t) {
			pids = append(pids, record.PID)
		}
	}
	return pids, nil
}

// servesTarget reports whether argv is the command line of a pusher of t, with or without the binary.
// The board and the landing target are one per hub, so their flag alone names them.
func servesTarget(argv []string, t Target) bool {
	command := fabriclayout.PusherCommand(fabriclayout.PusherFlags{})
	at := slices.Index(argv, command[len(command)-1])
	if at < 1 || argv[at-1] != command[0] {
		return false
	}
	flags := argv[at+1:]
	board := slices.Contains(flags, "--"+fabriclayout.PusherBoardFlag)
	landing := slices.Contains(flags, "--"+fabriclayout.PusherLandingFlag)
	switch t.Kind {
	case KindBoard:
		return board
	case KindLanding:
		return landing
	}
	worktree := slices.Index(flags, "--"+WorktreeFlag)
	return !board && !landing && worktree >= 0 && worktree+1 < len(flags) && flags[worktree+1] == t.Location.WorktreePath()
}

// lockOrTakeOver takes the pusher lock without waiting.
// When another pusher holds it and reads as stalled, it ends that pusher through deps.EndHolder.
// It then tries the lock once more.
// A holder it cannot end is written into the target's owed entry.
func lockOrTakeOver(deps Deps) (release func(), acquired bool, err error) {
	release, acquired, err = deps.Lock()
	if err != nil || acquired || deps.EndHolder == nil {
		return release, acquired, err
	}
	stalled, err := holderStalled(deps)
	if err != nil || !stalled {
		return nil, false, err
	}
	ended, endErr := deps.EndHolder(deps.Now())
	if endErr == nil {
		release, acquired, err = deps.Lock()
		if err != nil {
			return nil, false, err
		}
		if acquired {
			logger.Warn("runpusher: the pusher holding the lock made no attempt long past its due time, so this pusher took the lock over",
				"target", deps.Key, "ended", ended)
			return release, true, nil
		}
	}
	// A lock still held after an end that succeeded was taken by another pusher first.
	if !ended || endErr != nil {
		// One that took it while this pusher found nothing to end has recorded itself, and leaves no stalled holder.
		stalled, err = holderStalled(deps)
		if err != nil {
			return nil, false, errors.Join(endErr, err)
		}
		if stalled {
			noteTakeoverFailed(deps)
		}
	}
	return nil, false, endErr
}

// noteTakeoverFailed writes into the target's owed entry that its stalled lock holder could not be ended, and when.
// A stop of the pre-push check stays as the entry's reason.
// A failed write is logged, since the pusher is already leaving.
func noteTakeoverFailed(deps Deps) {
	err := pushledger.Update(deps.HubPath, deps.Key, func(entry pushledger.Entry, found bool) (pushledger.Entry, bool, error) {
		if !found || !entry.Owed() {
			return entry, found, nil
		}
		entry.TakeoverFailedAt = deps.Now()
		if !entry.CheckStop {
			entry.Declined = reasonHolderNotEnded
		}
		return entry, true, nil
	})
	if err != nil {
		logger.Warn("runpusher: the failed takeover is not written to the push ledger", "target", deps.Key, "error", err)
	}
}

// holderStalled reports whether the pusher holding the target's lock has stopped attempting.
// It has when it took the lock, and the target's owed attempt fell due, more than stalledHolderGrace ago.
// The ledger's times are wall-clock times, so a suspend of the machine counts toward the grace.
func holderStalled(deps Deps) (bool, error) {
	var holder HolderState
	if deps.Holder != nil {
		var err error
		if holder, err = deps.Holder(); err != nil {
			return false, err
		}
	}
	entry, _, err := pushledger.Read(deps.HubPath, deps.Key)
	if err != nil {
		return false, err
	}
	deadline, known := attemptDeadline(entry, holder, deps)
	cutoff := deps.Now().Add(-stalledHolderGrace)
	return known && cutoff.After(deadline) && cutoff.After(holder.Since), nil
}

// attemptDeadline returns the latest time a live holder of the entry's target acts next: its next attempt,
// or its next wake while it waits on the push-now mark.
// A milestone or a push-now mark may bring either sooner, never later.
// known is false when the entry owes no push.
func attemptDeadline(entry pushledger.Entry, holder HolderState, deps Deps) (deadline time.Time, known bool) {
	switch {
	case !entry.Owed():
		return time.Time{}, false
	case !holder.MarkWaitAt.IsZero():
		return holder.MarkWaitAt.Add(ceilingInterval(deps)), true
	}
	deadline = entry.OwedSince()
	if !entry.LastAttempt.IsZero() {
		interval := baseInterval(deps)
		if entry.IntervalS > 0 {
			interval = time.Duration(entry.IntervalS) * time.Second
		}
		deadline = later(deadline, entry.LastAttempt.Add(interval))
	}
	if entry.LastFailure == "" && deps.Key != pushledger.BoardKey && deps.Key != pushledger.LandingKey {
		deadline = later(deadline, later(entry.OwedSince(), entry.LastAttempt).Add(maxAge(deps)))
	}
	return deadline, true
}
