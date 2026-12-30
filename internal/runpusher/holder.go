// holder.go records which process holds a target's pusher lock, and what that pusher says of itself.
// It lets a new pusher end a holder that stopped attempting and take the lock over.

package runpusher

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
	// stalledStderrSuffix ends the name of the file a takeover keeps a stalled holder's standard error in.
	// The holder's goroutine stacks end that file.
	// For a hosted holder the file holds the goroutine stacks of its host alone.
	stalledStderrSuffix = ".stalled.stderr"
	// stalledHolderGrace is how far an owed attempt may run past its latest due time before its lock holder reads as stalled.
	// A live pusher's attempt may first wait out the machine's wait on its host, which grows to half an hour, and then push.
	// It is also the least age of a stalled holder's lock, and a start's wait after a takeover that ended nothing.
	stalledHolderGrace = time.Hour
	// endedHolderReleaseWait bounds the wait for an ended holder's lock to come free.
	endedHolderReleaseWait = 5 * time.Second
	// spawnedEndPasses is how many times an end of a hub's pushers lists their records,
	// so a pusher registered during the end is reached.
	spawnedEndPasses = 3
)

// HolderState is what the pusher holding a target's lock records about itself.
// The zero value is a holder that recorded nothing.
type HolderState struct {
	// Since is when the holder took the lock.
	Since time.Time
	// MarkWaitAt is when the holder began or last woke in its wait on the push-now mark, zero outside that wait.
	MarkWaitAt time.Time
	// InProcess marks a holder that runs on a goroutine of a process hosting its pushers.
	InProcess bool
}

// holderRecord names the process that holds a target's pusher lock, and holds its state.
// It stays on disk after the lock is released, so the process it names may be gone.
type holderRecord struct {
	PID int `json:"pid"`
	// StartTime tells the process from a later one under the same pid.
	StartTime  string    `json:"start_time,omitempty"`
	Since      time.Time `json:"since,omitzero"`
	MarkWaitAt time.Time `json:"mark_wait_at,omitzero"`
	// InProcess marks a holder that runs on a goroutine of a process hosting its pushers, whose end would end that host.
	InProcess bool `json:"in_process,omitempty"`
}

// holderPath returns the file that records the process holding the pusher lock of t.
func holderPath(t Target) string {
	return strings.TrimSuffix(LockPath(t), pusherLockSuffix) + holderSuffix
}

// stderrPath returns the file the spawned pushers of t append their standard error to.
func stderrPath(t Target) string {
	return fabriclayout.PusherStatePath(t.Location.HubPath, pusherFlags(t), fabriclayout.PusherStderrSuffix)
}

// stalledStderrPath returns the file a takeover keeps the goroutine stacks of the stalled holder of t in.
func stalledStderrPath(t Target) string {
	return strings.TrimSuffix(LockPath(t), pusherLockSuffix) + stalledStderrSuffix
}

// readHolder reads the holder record of t, reporting false when there is none.
func readHolder(t Target) (holderRecord, bool, error) {
	path := holderPath(t)
	return state.ReadJSON[holderRecord](path, path+pusherLockSuffix)
}

// readHolderState reads what the holder of the pusher lock of t recorded about itself.
func readHolderState(t Target) (HolderState, error) {
	record, _, err := readHolder(t)
	return HolderState{Since: record.Since, MarkWaitAt: record.MarkWaitAt, InProcess: record.InProcess}, err
}

// lockAsHolder takes the pusher lock of t without waiting, and records this process as its holder once it has it.
// In a process that hosts its pushers, the record marks the holder as in process.
// It then empties the stderr file of t,
// so the file holds only what was written since this holder took the lock.
// A failure to record the holder or to empty that file is only logged, and keeps the lock.
func lockAsHolder(t Target) (release func(), acquired bool, err error) {
	release, acquired, err = tryLock(LockPath(t))
	if err != nil || !acquired {
		return release, acquired, err
	}
	path := holderPath(t)
	startTime, _ := proc.StartTime(os.Getpid())
	record := holderRecord{PID: os.Getpid(), StartTime: startTime, Since: time.Now(), InProcess: hostsPushers()}
	if err := state.WriteJSON(path, path+pusherLockSuffix, record); err != nil {
		logger.Warn("runpusher: the pusher lock's holder is not recorded", "target", ledgerKey(t), "error", err)
	}
	if err := os.Truncate(stderrPath(t), 0); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("runpusher: the pushers' stderr file is not emptied", "target", ledgerKey(t), "error", err)
	}
	return release, true, nil
}

// recordMarkWait writes at into the holder record of t as when its holder last woke in its wait on the push-now mark.
// A zero at records that the holder left that wait.
// A failed write is only logged.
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

// endHolder ends the stalled pusher holding the lock of t, and reports whether it ended one.
// It ends the process the holder record names while that process still runs.
// With no such record, it ends each registered pusher of t that is old enough at now to be a stalled holder.
// Only a process registered under the hub's owner is ended.
// A holder registered nowhere, as one an operator started by hand, is left running and logged.
// A holder the record marks as in process is cancelled when this process hosts it.
// One another process hosts is left running and logged, since its end would end that process.
// Each process is first sent SIGQUIT, on which a Go pusher prints its goroutine stacks to its standard error.
// stacks is the file the holder's goroutine stacks are kept in, empty when none were captured.
func endHolder(t Target, now time.Time) (ended bool, stacks string, err error) {
	record, found, err := readHolder(t)
	if err != nil {
		return false, "", err
	}
	dir := fabriclayout.RunProcDir(t.Location.HubPath)
	var pids []int
	if startTime, running := proc.StartTime(record.PID); found && running && startTime == record.StartTime {
		if record.InProcess && record.PID == os.Getpid() {
			return endHostedHolder(t, record.Since)
		}
		if record.InProcess {
			logger.Warn("runpusher: the stalled pusher holding the lock runs inside another process hosting its pushers, "+
				"so it is not ended; a restart of that process frees the lock", "target", ledgerKey(t), "pid", record.PID)
			return false, "", nil
		}
		pids = []int{record.PID}
	} else if pids, err = registeredPushers(dir, t, now.Add(-stalledHolderGrace)); err != nil {
		return false, "", err
	}
	// An exited pusher's lock is free, and the next holder empties the stderr file,
	// so the copy is taken as soon as the pusher is gone.
	// A later copy that finds no dump leaves the earlier one standing.
	keep := func() {
		if kept := keepStalledStderr(t); kept != "" {
			stacks = kept
		}
	}
	var leftErrs []error
	for _, pid := range pids {
		processes, err := runproc.QuitRecord(dir, runproc.HubOwner, pid, os.Getpid(), keep)
		ended = ended || len(processes) > 0
		switch {
		case err == nil:
		case len(processes) == 0:
			logger.Warn("runpusher: the SIGQUIT of the stalled pusher failed, so its goroutine stacks may not be captured",
				"target", ledgerKey(t), "pid", pid, "error", err)
		default:
			// The pusher exited on the quit, so no later end finds what it left.
			leftErrs = append(leftErrs, err)
		}
	}
	// A pusher that outlived the grace has printed its dump and not exited.
	if len(pids) > 0 {
		keep()
	}
	for _, pid := range pids {
		processes, err := runproc.EndRecord(dir, runproc.HubOwner, pid, os.Getpid())
		ended = ended || len(processes) > 0
		if err != nil {
			return ended, stacks, err
		}
	}
	if err := errors.Join(leftErrs...); err != nil {
		return ended, stacks, err
	}
	if !ended {
		logger.Warn("runpusher: the stalled pusher holding the lock cannot be ended, since neither its holder record "+
			"nor the process records name a process to end", "target", ledgerKey(t))
		return false, "", nil
	}
	// A process reads as gone once its main thread has exited, while its other threads may still hold the lock.
	held, free, err := lock.AcquireWriteLockWithin(LockPath(t), endedHolderReleaseWait)
	if err != nil || !free {
		return true, stacks, err
	}
	return true, stacks, held.Release()
}

// keepStalledStderr copies the stderr file of t to the stalled-stderr file of t and returns the copy's path.
// It copies only a file that holds a SIGQUIT goroutine dump.
// Without one, as a holder whose standard error goes elsewhere leaves the file, it returns empty.
// A failed copy is only logged, and returns empty.
func keepStalledStderr(t Target) string {
	content, err := os.ReadFile(stderrPath(t))
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !bytes.Contains(content, []byte(proc.QuitDumpHeader))) {
		return ""
	}
	kept := stalledStderrPath(t)
	if err == nil {
		err = os.WriteFile(kept, content, 0o644)
	}
	if err != nil {
		logger.Warn("runpusher: the stalled pusher's goroutine stacks are not kept", "target", ledgerKey(t), "error", err)
		return ""
	}
	return kept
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
	flags, isPusher := pusherArguments(argv)
	if !isPusher {
		return false
	}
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

// pusherArguments returns what follows the pusher verb in argv, a command line with or without the binary.
// It reports false for the command line of any other process.
func pusherArguments(argv []string) (flags []string, isPusher bool) {
	command := fabriclayout.PusherCommand(fabriclayout.PusherFlags{})
	at := slices.Index(argv, command[len(command)-1])
	if at < 1 || argv[at-1] != command[0] {
		return nil, false
	}
	return argv[at+1:], true
}

// EndSpawned ends every pusher process registered in the hub at hub, whatever target it serves.
// It returns what it ended, and goes past a pusher that could not be ended.
// A push cut off stays owed in the push ledger, so the target's next pusher makes it.
// A pusher that runs inside another process is left to that process's end.
func EndSpawned(hub string) ([]runproc.Ended, error) {
	dir := fabriclayout.RunProcDir(hub)
	var ended []runproc.Ended
	var failures []error
	attempted := map[string]bool{}
	for range spawnedEndPasses {
		records, err := runproc.List(dir, runproc.HubOwner)
		if err != nil {
			return ended, errors.Join(append(failures, err)...)
		}
		found := false
		for _, record := range records {
			key := strconv.Itoa(record.PID) + "-" + record.StartTime
			if _, isPusher := pusherArguments(record.Argv); !isPusher || attempted[key] {
				continue
			}
			attempted[key], found = true, true
			processes, err := runproc.EndRecord(dir, runproc.HubOwner, record.PID, os.Getpid())
			ended = append(ended, processes...)
			failures = append(failures, err)
		}
		if !found {
			break
		}
	}
	return ended, errors.Join(failures...)
}

// AwaitPusherLocks waits for each pusher lock of the hub at hub to come free, and leaves it free.
// It returns an error that names each still held after a bounded wait.
func AwaitPusherLocks(hub string) error {
	dir := filepath.Dir(fabriclayout.PusherStatePath(hub, fabriclayout.PusherFlags{Board: true}, pusherLockSuffix))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), pusherLockSuffix) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		// A process reads as gone once its main thread has exited, while its other threads may still hold the lock.
		held, free, err := lock.AcquireWriteLockWithin(path, endedHolderReleaseWait)
		switch {
		case err != nil:
			failures = append(failures, err)
		case !free:
			failures = append(failures, fmt.Errorf("runpusher: %s is still held after the pushers were ended (%s)", path, lock.HolderNote(path)))
		default:
			failures = append(failures, held.Release())
		}
	}
	return errors.Join(failures...)
}

// lockOrTakeOver takes the pusher lock without waiting,
// and takes it over from a holder that reads as stalled, ending that holder through deps.EndHolder.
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
	ended, stacks, endErr := deps.EndHolder(deps.Now())
	// The took-over line below names the kept stacks, so every other way out names them here.
	defer func() {
		if !acquired && stacks != "" {
			logger.Warn("runpusher: the lock of the stalled pusher was not taken over, and that pusher's goroutine stacks are kept",
				"target", deps.Key, "stacks", stacks, "error", endErr)
		}
	}()
	if endErr == nil {
		release, acquired, err = deps.Lock()
		if err != nil {
			return nil, false, err
		}
		if acquired {
			logger.Warn("runpusher: the pusher holding the lock made no attempt long past its due time, so this pusher took the lock over",
				"target", deps.Key, "ended", ended, "stacks", stacks)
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
// A failed write is only logged.
func noteTakeoverFailed(deps Deps) {
	reason := reasonHolderNotEnded
	if deps.Holder != nil {
		holder, err := deps.Holder()
		if err != nil {
			logger.Warn("runpusher: the stalled holder's record is not read", "target", deps.Key, "error", err)
		} else if holder.InProcess {
			reason = reasonHolderInProcess
		}
	}
	err := pushledger.Update(deps.HubPath, deps.Key, func(entry pushledger.Entry, found bool) (pushledger.Entry, bool, error) {
		if !found || !entry.Owed() {
			return entry, found, nil
		}
		entry.TakeoverFailedAt = deps.Now()
		if !entry.CheckStop {
			entry.Declined = reason
		}
		return entry, true, nil
	})
	if err != nil {
		logger.Warn("runpusher: the failed takeover is not written to the push ledger", "target", deps.Key, "error", err)
	}
}

// holderStalled reports whether the pusher holding the target's lock has stopped attempting.
// It has when it took the lock, and the target's owed attempt fell due, more than the stalled-holder grace ago.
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
