// loopwait.go implements the --until-stop invocation: the waiter that starts or follows the loop and prints its envelope.
// It also reports the stop for a loop that is gone.
// The loop itself, which the waiter spawns or runs in its own process, is runLoop in loop.go.

package shedverbs

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/gopanic"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

const (
	// loopLockGrace is how long a starting loop waits for the loop lock before it gives up.
	// A liveness probe holds the lock for an instant, so the wait must outlast one.
	loopLockGrace = 5 * time.Second
	// waitPollFloor is the waiter's first wait, and the wait it returns to when something changed.
	waitPollFloor = time.Second
	// waitPollCeiling is the longest wait the waiter backs off to while nothing changes.
	waitPollCeiling = 30 * time.Second
	// DriverBeatStale is the age past which a waiter's beat no longer shows the waiter alive.
	// A live waiter rewrites its beat at least once per waitPollCeiling, so its beat never gets this old.
	DriverBeatStale = 3 * waitPollCeiling
)

// ReadDriverBeat returns the time a waiter last rewrote the beat at path, and found false when there is none.
// Any other read error is returned.
func ReadDriverBeat(path string) (at time.Time, found bool, err error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return info.ModTime(), true, nil
}

// writeBeat rewrites the waiter's beat at path with this process's pid, so its modification time is now.
// An empty path writes nothing.
// A failed write is logged through failures and never ends the wait, since a stale beat only costs its reader a probe.
func writeBeat(path string, failures *logger.Episode) {
	if path == "" {
		return
	}
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err == nil {
		err = os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)
	}
	if err != nil {
		failures.Fail("shed: the waiter could not write its beat", "path", path, "error", err.Error())
		return
	}
	failures.Recover("shed: the waiter writes its beat again", "path", path)
}

// loopFollow is the loop a waiter follows.
type loopFollow struct {
	// id is the followed loop's id, empty until a loop is adopted.
	id string
	// spawned is closed when the process the waiter itself spawned exits; nil for a loop the waiter found already running.
	spawned <-chan struct{}
}

// waitEnd is how a wait on a loop ended.
type waitEnd int

const (
	// waitDelivered means an envelope carrying the followed loop's id is in hand.
	waitDelivered waitEnd = iota
	// waitDead means the loop left a pid record and is gone without an envelope, or the teardown's mark stands.
	waitDead
	// waitExitedEarly means the loop is gone and never recorded itself.
	waitExitedEarly
	// waitRedecide means the lock read free before any loop was adopted, so the invocation decides again.
	waitRedecide
)

// loopWaitResult is what a wait on a loop found.
type loopWaitResult struct {
	end waitEnd
	// file is the envelope of a delivered end.
	file loopEnvelopeFile
	// retired is true when file came from the delivered record, which another invocation already retired.
	retired bool
	// record is the pid record of a dead end.
	record LoopPIDRecord
}

// runUntilStop is the --until-stop invocation: it prints the one envelope of the run's loop.
// When no loop runs it starts one first, detached, or in its own process under LoopSpec.InProcess.
// argv is the command line a loop's child steps run, which a detached loop receives with the flags that select it.
// It first reads the loop lock, the pid file and the envelope file:
// a free lock beside the teardown's mark, or beside a pid file and no envelope, reports a dead loop;
// a held lock follows the loop the pid file names, or waits for a pid file;
// a free lock beside an envelope delivers it while it is current and retires it undelivered otherwise;
// anything else spawns a loop and follows it.
// It writes the waiter's beat before its first read and at every wake of its waits.
func runUntilStop(ctx context.Context, spec *Spec, argv []string, out io.Writer) int {
	loop := spec.Loop
	rerun := fmt.Sprintf("lym shed step %s --until-stop", spec.RunID)
	if err := os.MkdirAll(filepath.Dir(loop.EnvelopePath), 0o755); err != nil {
		return output.Err(out, fmt.Sprintf("shedverbs: create the loop directory: %v; way forward: re-run %s", err, rerun))
	}
	var beatFailures logger.Episode
	writeBeat(loop.BeatPath, &beatFailures)
	for {
		lockFree := loopLockFree(loop.LockPath)
		record, hasRecord, err := ReadLoopPIDRecord(loop.PIDPath)
		if err != nil {
			return output.Err(out, fmt.Sprintf("%v; way forward: delete %s once no loop of this run is alive, then re-run %s", err, loop.PIDPath, rerun))
		}
		file, hasEnvelope := readLoopEnvelopeFile(loop.EnvelopePath)

		var follow loopFollow
		switch {
		case lockFree && hasRecord && record.LoopID == TeardownLoopID:
			return deadLoopStop(ctx, spec, record, out)
		case !lockFree && hasRecord:
			follow.id = record.LoopID
		case !lockFree:
		case hasRecord && !hasEnvelope:
			return deadLoopStop(ctx, spec, record, out)
		case hasEnvelope:
			status, present := readStatusFile(spec)
			if present && envelopeCurrent(file.Envelope, status) {
				return deliverEnvelope(spec, out, file)
			}
			logger.Info("shed: retiring a stale loop envelope", "loop_id", file.LoopID)
			retireEnvelope(spec, file)
			continue
		default:
			loopID := logger.NewTraceID()
			if loop.Spawn == nil && loop.InProcess {
				follow = loopFollow{id: loopID, spawned: runLoopInProcess(ctx, spec, loopID, argv, &beatFailures)}
				break
			}
			spawn := loop.Spawn
			if spawn == nil {
				spawn = func(spawnArgv []string) (<-chan struct{}, error) { return spawnLoop(ctx, spec, loopID, spawnArgv) }
			}
			spawned, err := spawn(append(slices.Clone(argv), "--"+UntilStopFlag, "--"+LoopKeeperFlag+"="+loopID))
			if err != nil {
				return output.Err(out, fmt.Sprintf("%v; way forward: re-run %s", err, rerun))
			}
			follow = loopFollow{id: loopID, spawned: spawned}
		}

		result, err := waitLoopEnvelope(ctx, spec, &follow, &beatFailures)
		if err != nil {
			return output.Err(out, fmt.Sprintf("shedverbs: stopped waiting for the loop of run %s: %v; way forward: the loop keeps running, re-run %s to wait for it again", spec.RunID, err, rerun))
		}
		switch result.end {
		case waitDelivered:
			if result.retired {
				return printEnvelope(out, result.file)
			}
			return deliverEnvelope(spec, out, result.file)
		case waitDead:
			return deadLoopStop(ctx, spec, result.record, out)
		case waitExitedEarly:
			return loopExitedEarlyStop(ctx, spec, follow.id, out)
		}
	}
}

// spawnLoop starts the keeper of loop loopID: spec.Loop.Executable with argv.
// The keeper's output is appended to the loop log, and it is configured to outlive the waiter.
// A Windows start refused for breakaway is retried without it, so such a keeper lives only as long as the shell's job.
// The loop log gets a mark that the loop is starting before the keeper starts.
// It gets a second mark naming the keeper's pid and exit status once the spawn reaps it.
// The channel it returns is closed when the keeper exits, after that mark is written.
// A panic of the goroutine that reaps the keeper goes to the catcher ctx carries.
func spawnLoop(ctx context.Context, spec *Spec, loopID string, argv []string) (<-chan struct{}, error) {
	loop := spec.Loop
	if err := os.MkdirAll(filepath.Dir(loop.LogPath), 0o755); err != nil {
		return nil, fmt.Errorf("shedverbs: create the loop log directory: %w", err)
	}
	logFile, err := os.OpenFile(loop.LogPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("shedverbs: open the loop log: %w", err)
	}
	defer logFile.Close()
	if _, err := logFile.WriteString(newlineIfUnterminated(loop.LogPath) + loopLogMark(loopID, loopStartingMark)); err != nil {
		logger.Warn("shed: could not mark the loop's start in the loop log", "loop_id", loopID, "error", err.Error())
	}

	start := func(detach func(*exec.Cmd)) (*exec.Cmd, error) {
		cmd := exec.Command(loop.Executable, argv...)
		cmd.Dir = loop.Dir
		cmd.Stdout, cmd.Stderr = logFile, logFile
		detach(cmd)
		return cmd, cmd.Start()
	}
	cmd, err := start(proc.DetachBreakaway)
	if err != nil && proc.IsBreakawayRefused(err) {
		logger.Warn("shed: the loop spawn was refused breakaway, so it lives only as long as the shell's job", "error", err.Error())
		cmd, err = start(proc.Detach)
	}
	if err != nil {
		return nil, fmt.Errorf("shedverbs: start the loop %q: %w", loop.Executable, err)
	}
	pid := cmd.Process.Pid
	logger.Info("shed: loop keeper spawned", "pid", pid, "executable", loop.Executable, "log", loop.LogPath)
	exited := make(chan struct{})
	gopanic.Go(ctx, func() {
		waitErr := cmd.Wait()
		logger.Info("shed: spawned loop keeper exited", "pid", pid, "error", errorText(waitErr))
		status := "exit status 0"
		if waitErr != nil {
			status = waitErr.Error()
		}
		appendLoopLogMark(loop.LogPath, loopLogMark(loopID, fmt.Sprintf("keeper process %d exited: %s", pid, status)))
		close(exited)
	})
	return exited, nil
}

// runLoopInProcess runs loop loopID in the waiter's own process to its end.
// It returns a closed channel, the exit of a spawn that has ended.
// argv is the command line of the loop's child steps after the executable.
// It marks the loop's start in the loop log, as a spawn does.
// While the loop steps it rewrites the waiter's beat once per waitPollCeiling.
// A failed write is logged through beatFailures.
// The loop runs without LoopSpec.OnStart.
// A panic outside the loop's stepping is recovered and marked in the loop log as the exit of the loop's process,
// so the waiter reports the loop as one gone without an envelope.
// A panic of a goroutine the loop starts through its context is marked the same way and raised again,
// so it ends the process and a later waiter finds the mark.
func runLoopInProcess(ctx context.Context, spec *Spec, loopID string, argv []string, beatFailures *logger.Episode) <-chan struct{} {
	loop := spec.Loop
	appendLoopLogMark(loop.LogPath, loopLogMark(loopID, loopStartingMark))
	logger.Info("shed: the loop runs in the waiter's process", "loop_id", loopID, "pid", os.Getpid(), "log", loop.LogPath)
	stopBeat := make(chan struct{})
	beatStopped := make(chan struct{})
	gopanic.Go(ctx, func() {
		defer close(beatStopped)
		for {
			timer := time.NewTimer(waitPollCeiling)
			select {
			case <-stopBeat:
				timer.Stop()
				return
			case <-timer.C:
				writeBeat(loop.BeatPath, beatFailures)
			}
		}
	})
	inProcess := *spec
	inProcess.Loop.OnStart = nil
	markPanic := func(recovered any, stack []byte) {
		logger.Error("shed: the loop panicked in the waiter's process", "loop_id", loopID, "panic", fmt.Sprint(recovered), "stack", string(stack))
		appendLoopLogMark(loop.LogPath, loopLogMark(loopID, fmt.Sprintf("process %d panicked in the waiter's process: %v", os.Getpid(), recovered)))
	}
	loopCtx := gopanic.WithCatcher(ctx, func(recovered any, stack []byte) {
		markPanic(recovered, stack)
		panic(recovered)
	})
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				markPanic(recovered, debug.Stack())
			}
		}()
		runLoop(loopCtx, &inProcess, loopID, argv, io.Discard)
	}()
	close(stopBeat)
	<-beatStopped
	ended := make(chan struct{})
	close(ended)
	return ended
}

// loopLogMarkPrefix opens every line lym writes into the loop log about a loop's process, as opposed to the output of the loop and its children.
const loopLogMarkPrefix = "lym shed: loop "

// loopStartingMark is the text of the mark a spawn writes before it starts a loop's process; a loop's lines in the loop log follow its last such mark.
const loopStartingMark = "starting"

// reconciledStepsMarkText opens the text of the mark a loop writes about the steps it reconciled at its start.
// The mark is information about the loop's start and records no exit.
const reconciledStepsMarkText = "reconciled the steps whose process is gone: "

// loopLogMark is the loop log line that records text about the process of loop loopID.
func loopLogMark(loopID, text string) string {
	return loopLogMarkPrefix + loopID + " " + text + "\n"
}

// loopExitEvidence returns the clauses a gone loop's stop detail carries about how loop loopID ended.
// It reads the loop log at loop.LogPath after that loop's last starting mark.
// The first clause lists the marks lym wrote about the loop's processes.
// Such marks include a terminating signal the loop received, the reason it ended without an envelope,
// and the exit statuses of the loop and of any keeper it has.
// A mark about the steps the loop reconciled at its start is no exit record, so it does not count as one.
// With no exit mark it says the exit is not recorded and why:
// the log holds no starting mark of the loop, or no process marked the exit.
// An unmarked exit also names what ended the loop.
// It judges by bootID, the id of the boot the loop started in, against the machine's boot id now.
// bootID is empty when unknown.
// It then lists the reconciliation marks as the loop's marks.
// When the loop has output of its own, a second clause carries an excerpt of it; a finished child's output is left out.
// The excerpt is a Go crash's first lines, or otherwise the last lines.
// A log with no starting mark for the loop yields the first clause alone, since its lines cannot be told from other loops' lines.
func loopExitEvidence(loop LoopSpec, loopID, bootID string) string {
	marks, output, started := loopLogLinesOf(loop.LogPath, loopID)
	reconciledPrefix := loopLogMarkPrefix + loopID + " " + reconciledStepsMarkText
	var informational []string
	exitRecorded := false
	for _, mark := range marks {
		if strings.HasPrefix(mark, reconciledPrefix) {
			informational = append(informational, mark)
		} else {
			exitRecorded = true
		}
	}
	var evidence string
	switch {
	case exitRecorded:
		evidence = "; loop exit: " + strings.Join(marks, " | ")
	case !started:
		evidence = "; loop exit: not recorded, since the loop log holds no start mark of loop " + loopID
	default:
		evidence = "; loop exit: not recorded, since no process marked the loop's exit" + unmarkedExitCause(loop, bootID)
		if len(informational) > 0 {
			evidence += "; loop marks: " + strings.Join(informational, " | ")
		}
	}
	if excerpt := outputExcerpt(output); excerpt != "" {
		evidence += "; loop log: " + excerpt
	}
	return evidence
}

// unmarkedExitCause returns the clause naming what ended a loop whose exit no process marked.
// No process can mark a stop of the machine, nor a kill of the loop and any keeper of it by a signal no process catches.
// recordedBootID is the id of the boot the loop started in.
// A machine whose boot id now differs from it has booted since, which names the stop.
// One whose id equals it has not, which names the kill.
// Either id unknown, the recorded one as the empty string, names both.
// The causes are stated as likely, since a kill followed by a boot cannot be told from a boot that killed the loop.
func unmarkedExitCause(loop LoopSpec, recordedBootID string) string {
	if current, known := currentBootID(loop); known && recordedBootID != "" {
		if current != recordedBootID {
			return ", and the machine has booted since the loop started, so a stop of the machine likely ended it"
		}
		return ", and the machine has not booted since the loop started, so a kill of the loop and any keeper of it that no process can catch likely ended it, as by SIGKILL or the out-of-memory killer"
	}
	return ", as after a kill of the loop and any keeper of it that no process can catch or a stop of the machine"
}

// currentBootID returns the id of the machine's current boot through loop.BootID, or proc.BootID when that is nil.
// It reports false when the id cannot be read.
func currentBootID(loop LoopSpec) (string, bool) {
	if loop.BootID == nil {
		return proc.BootID()
	}
	return loop.BootID()
}

// lymEndCause returns the stop cause of loop loopID when the loop log at logPath marks it as signalled by a lym end:
// ResumeStopCause for an end the run's next driver resumes, DeliberateStopCause for any other.
// It returns "" when no mark names a lym end.
func lymEndCause(logPath, loopID string) string {
	marks, _, _ := loopLogLinesOf(logPath, loopID)
	prefix := loopLogMarkPrefix + loopID + " received signal "
	for _, mark := range marks {
		if !strings.HasPrefix(mark, prefix) {
			continue
		}
		switch {
		case strings.Contains(mark, resumedByLymMarkText):
			return ResumeStopCause
		case strings.Contains(mark, endedByLymMarkText):
			return DeliberateStopCause
		}
	}
	return ""
}

// loopProcessExitRecorded reports whether the loop log at logPath holds the mark of the exit of loop loopID's process.
func loopProcessExitRecorded(logPath, loopID string) bool {
	marks, _, _ := loopLogLinesOf(logPath, loopID)
	prefix := loopLogMarkPrefix + loopID + " process "
	return slices.ContainsFunc(marks, func(mark string) bool { return strings.HasPrefix(mark, prefix) })
}

// loopLogLinesOf splits the lines of the loop log at logPath after loop loopID's last starting mark.
// It returns the marks lym wrote about that loop and the loop's own output lines.
// The output of finished children is left out.
// started reports whether the log holds a starting mark for the loop; a log with none yields no lines.
func loopLogLinesOf(logPath, loopID string) (marks, output []string, started bool) {
	data, _ := os.ReadFile(logPath)
	lines := strings.Split(string(data), "\n")
	startLine := strings.TrimSuffix(loopLogMark(loopID, loopStartingMark), "\n")
	start := -1
	for i, line := range lines {
		if line == startLine {
			start = i
		}
	}
	ownPrefix := loopLogMarkPrefix + loopID + " "
	if start >= 0 {
		for _, line := range lines[start+1:] {
			switch {
			case strings.HasPrefix(line, ownPrefix):
				marks = append(marks, line)
			case !strings.HasPrefix(line, loopLogMarkPrefix) && !strings.HasPrefix(line, loopChildOutputPrefix):
				output = append(output, line)
			}
		}
	}
	return marks, output, start >= 0
}

// loopSnapshot is what one look at the loop's files and lock found.
type loopSnapshot struct {
	lockFree     bool
	record       LoopPIDRecord
	hasRecord    bool
	envelope     loopEnvelopeFile
	hasEnvelope  bool
	delivered    loopEnvelopeFile
	hasDelivered bool
	spawnExited  bool
}

// takeSnapshot looks at the waiter's own spawn first, then the loop lock and the pid file, then the envelope file and the followed loop's delivered record.
// That order is what makes a loop that finished between two looks show up as a delivered envelope and never as a gone one:
// a spawn seen exited has written everything it will write before the files are read,
// and a loop writes its envelope before it removes its pid file and releases its lock.
// A pid file read error is logged through failures, owned by the caller for the length of its wait: a Warn at the first failure, Debug while it repeats and an Info when it reads again.
func takeSnapshot(loop LoopSpec, follow loopFollow, failures *logger.Episode) loopSnapshot {
	var snap loopSnapshot
	if follow.spawned != nil {
		select {
		case <-follow.spawned:
			snap.spawnExited = true
		default:
		}
	}
	snap.lockFree = loopLockFree(loop.LockPath)
	record, found, err := ReadLoopPIDRecord(loop.PIDPath)
	if err != nil {
		failures.Fail("shed: the waiter could not read the loop pid file", "error", err.Error())
	} else {
		failures.Recover("shed: the waiter reads the loop pid file again")
		snap.record, snap.hasRecord = record, found
	}
	snap.envelope, snap.hasEnvelope = readLoopEnvelopeFile(loop.EnvelopePath)
	if validLoopID(follow.id) {
		snap.delivered, snap.hasDelivered = readLoopEnvelopeFile(loop.Delivered(follow.id))
	}
	return snap
}

// key renders the snapshot so two looks can be compared for a change.
func (s loopSnapshot) key(followedID string) string {
	return fmt.Sprint(followedID, s.lockFree, s.record, s.hasRecord, s.envelope.LoopID, s.hasEnvelope, s.delivered.LoopID, s.hasDelivered, s.spawnExited)
}

// waitLoopEnvelope waits on the followed loop until it can say how the wait ended.
// It looks again on a timer that starts at waitPollFloor, doubles up to waitPollCeiling while nothing changes and returns to the floor on a change;
// a file event in the steps directory, or the exit of the waiter's own spawn, only cuts the current wait short, so a loop that dies without touching a file is still seen at the next tick.
// Each look first rewrites the waiter's beat, logging a failed write through beatFailures.
// It returns the context's error when the wait is cancelled.
func waitLoopEnvelope(ctx context.Context, spec *Spec, follow *loopFollow, beatFailures *logger.Episode) (loopWaitResult, error) {
	loop := spec.Loop
	events, stopWatching := watchLoopFiles(ctx, loop)
	defer stopWatching()

	delay := waitPollFloor
	previous := ""
	var pidFileFailures logger.Episode
	for {
		writeBeat(loop.BeatPath, beatFailures)
		snap := takeSnapshot(loop, *follow, &pidFileFailures)
		if result, done := judgeSnapshot(follow, snap); done {
			return result, nil
		}
		key := snap.key(follow.id)
		if key == previous {
			delay = min(delay*2, waitPollCeiling)
		} else {
			delay = waitPollFloor
		}
		previous = key

		var spawnExit <-chan struct{}
		if !snap.spawnExited {
			spawnExit = follow.spawned
		}
		if err := pauseWait(ctx, loop, delay, events, spawnExit); err != nil {
			return loopWaitResult{}, err
		}
	}
}

// judgeSnapshot decides from one look whether the wait is over, and adopts another loop's id into follow where the look shows the followed loop was replaced.
// A loop's envelope, or its delivered record, ends the wait first; a free lock beside the teardown's mark ends every wait;
// otherwise a held lock keeps waiting, and a free lock ends it unless the waiter's own spawn is still starting.
func judgeSnapshot(follow *loopFollow, snap loopSnapshot) (loopWaitResult, bool) {
	if follow.id != "" {
		if snap.hasEnvelope && snap.envelope.LoopID == follow.id {
			return loopWaitResult{end: waitDelivered, file: snap.envelope}, true
		}
		if snap.hasDelivered {
			return loopWaitResult{end: waitDelivered, file: snap.delivered, retired: true}, true
		}
	}
	if snap.lockFree && snap.hasRecord && snap.record.LoopID == TeardownLoopID {
		return loopWaitResult{end: waitDead, record: snap.record}, true
	}

	if follow.id == "" {
		switch {
		case snap.lockFree:
			return loopWaitResult{end: waitRedecide}, true
		case !snap.hasRecord:
			return loopWaitResult{}, false
		}
		follow.id = snap.record.LoopID
		return judgeSnapshot(follow, snap)
	}

	if !snap.lockFree {
		if snap.spawnExited && snap.hasRecord && snap.record.LoopID != follow.id {
			follow.id = snap.record.LoopID
			return judgeSnapshot(follow, snap)
		}
		return loopWaitResult{}, false
	}
	if follow.spawned != nil && !snap.spawnExited {
		return loopWaitResult{}, false
	}
	switch {
	case snap.hasRecord && snap.record.LoopID == follow.id:
		return loopWaitResult{end: waitDead, record: snap.record}, true
	case snap.hasRecord:
		follow.id = snap.record.LoopID
		return judgeSnapshot(follow, snap)
	case snap.hasEnvelope:
		follow.id = snap.envelope.LoopID
		return judgeSnapshot(follow, snap)
	}
	return loopWaitResult{end: waitExitedEarly}, true
}

// pauseWait waits delay, or until a file event or the exit of the waiter's own spawn, or until ctx ends.
// spec.Loop.Sleep, when set, replaces the whole wait.
func pauseWait(ctx context.Context, loop LoopSpec, delay time.Duration, events, spawnExit <-chan struct{}) error {
	if loop.Sleep != nil {
		return loop.Sleep(ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	case <-events:
	case <-spawnExit:
	}
	return nil
}

// watchLoopFiles watches the steps directory for the loop's envelope and pid files.
// It returns a nil channel and a no-op stop where no watch opens, and the waiter then polls on its timer alone.
// The production watch's forwarding goroutine hands a panic to the catcher ctx carries.
func watchLoopFiles(ctx context.Context, loop LoopSpec) (<-chan struct{}, func()) {
	watch := loop.Watch
	if watch == nil {
		watch = func(dir string, names ...string) (<-chan struct{}, func(), error) {
			return watchDirectory(ctx, dir, names...)
		}
	}
	events, stop, err := watch(filepath.Dir(loop.EnvelopePath), filepath.Base(loop.EnvelopePath), filepath.Base(loop.PIDPath))
	if err != nil || stop == nil {
		logger.Debug("shed: the waiter could not watch the loop directory and polls instead", "error", errorText(err))
		return nil, func() {}
	}
	return events, stop
}

// watchDirectory is the production Watch: it forwards the events of an fswatch watcher as bare wake-ups.
// A panic of the forwarding goroutine goes to the catcher ctx carries.
func watchDirectory(ctx context.Context, dir string, names ...string) (<-chan struct{}, func(), error) {
	watcher, err := fswatch.Watch(dir, names...)
	if err != nil {
		return nil, nil, err
	}
	wake := make(chan struct{}, 1)
	gopanic.Go(ctx, func() {
		for range watcher.Events() {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	})
	return wake, func() { _ = watcher.Close() }, nil
}

// envelopeCurrent reports whether a loop's envelope still describes the run: its loop.current_producer, loop.history_length and loop.state match the status file.
func envelopeCurrent(envelope []byte, st shedengine.Status) bool {
	var decoded struct {
		Loop struct {
			CurrentProducer string `json:"current_producer"`
			HistoryLength   int    `json:"history_length"`
			State           string `json:"state"`
		} `json:"loop"`
	}
	if json.Unmarshal(envelope, &decoded) != nil {
		return false
	}
	return decoded.Loop.CurrentProducer == st.CurrentProducer &&
		decoded.Loop.HistoryLength == len(st.History) &&
		decoded.Loop.State == string(st.State)
}

// printEnvelope prints the envelope of file and returns its exit code.
func printEnvelope(out io.Writer, file loopEnvelopeFile) int {
	_, _ = out.Write(append(slices.Clone([]byte(file.Envelope)), '\n'))
	var decoded struct {
		OK bool `json:"ok"`
	}
	if json.Unmarshal(file.Envelope, &decoded) == nil && decoded.OK {
		return 0
	}
	return 1
}

// deliverEnvelope prints file's envelope and retires it.
func deliverEnvelope(spec *Spec, out io.Writer, file loopEnvelopeFile) int {
	code := printEnvelope(out, file)
	retireEnvelope(spec, file)
	return code
}

// retireEnvelope renames the loop envelope file onto the delivered record of file's loop, so the next invocation starts a fresh loop and a later loop's delivery lands in its own record.
// It leaves the file alone when it has since been replaced by another loop's envelope.
// With the loop lock free it also removes a pid file left beside the envelope by the same loop, since the envelope proves that loop finished; the teardown's mark stays.
func retireEnvelope(spec *Spec, file loopEnvelopeFile) {
	loop := spec.Loop
	if !validLoopID(file.LoopID) {
		logger.Warn("shed: a loop envelope names an unusable loop id and is left in place", "loop_id", file.LoopID)
		return
	}
	if current, found := readLoopEnvelopeFile(loop.EnvelopePath); found && current.LoopID == file.LoopID {
		if err := os.Rename(loop.EnvelopePath, loop.Delivered(file.LoopID)); err != nil && !os.IsNotExist(err) {
			logger.Warn("shed: could not retire a loop envelope", "loop_id", file.LoopID, "error", err.Error())
		}
	}
	record, found, err := ReadLoopPIDRecord(loop.PIDPath)
	if err != nil || !found || record.LoopID != file.LoopID || !loopLockFree(loop.LockPath) {
		return
	}
	if err := os.Remove(loop.PIDPath); err != nil && !os.IsNotExist(err) {
		logger.Warn("shed: could not retire a loop pid file", "loop_id", file.LoopID, "error", err.Error())
	}
}

// recordedStopFiles returns the trace copy and captured stderr paths of the child rec records, or two empty paths when rec records no trace id or the arming module told no StopFiles.
func recordedStopFiles(loop LoopSpec, rec LoopPIDRecord) (traceCopy, stderr string) {
	if rec.TraceID == "" || loop.StopFiles == nil {
		return "", ""
	}
	return loop.StopFiles(rec.TraceID)
}

// inFlightAt reports whether the record names a child that was still in flight when the status file read status:
// the status file still reads the producer and history length recorded when that child started.
func (r LoopPIDRecord) inFlightAt(status shedengine.Status) bool {
	return r.hasChild() && r.CurrentProducer == status.CurrentProducer && r.HistoryLength == len(status.History)
}

const (
	// keeperMarkPoll is how long a dead-loop stop waits between two looks for the keeper's exit mark.
	keeperMarkPoll = 100 * time.Millisecond //lym:one-shot bounded re-read of at most keeperMarkLooks
	// keeperMarkLooks is how many times a dead-loop stop looks for the keeper's exit mark.
	// After the last look it reports the loop's exit as not recorded.
	keeperMarkLooks = 10
)

// awaitLoopProcessExitMark waits a bounded time for the loop log to hold the mark of loop loopID's process exit.
// The keeper writes that mark.
// The keeper writes it after the loop has released its lock.
// A waiter that sees the free lock can therefore look before the mark lands.
// It returns at once when the mark is there, and when ctx ends.
func awaitLoopProcessExitMark(ctx context.Context, loop LoopSpec, loopID string) {
	for range keeperMarkLooks {
		if loopProcessExitRecorded(loop.LogPath, loopID) {
			return
		}
		if err := pauseWait(ctx, loop, keeperMarkPoll, nil, nil); err != nil {
			return
		}
	}
}

// deadLoopStop reports a loop that is gone without an envelope, or the teardown's mark, as an interrupted stop with cause loop-exited.
// The cause is DeliberateStopCause instead for the teardown's mark,
// and when the loop log marks a lym end as the loop's sender.
// The envelope's loop object then carries deliberate_stop.
// For a lym end the run's next driver resumes, the cause is ResumeStopCause and the loop object carries resume_stop.
// It first kills what is left of the loop's step tree, then writes the run failed while the status file reads running.
// The stop's detail names the step in flight in the child the pid file records, with its trace id.
// A child moves the status file itself, when it skips gated rows and when it commits its row's verdict.
// Once the status file has moved to another producer, that producer is the step in flight in two cases:
// the move was the run's first write, or it was a skip that left the run neither done nor paused.
// The detail then names it, and the step the child started at when the pid file records one.
// After any other move the detail names no step in flight;
// it says the child finished a row and where it moved the status file.
// Then come how the loop ended, from the loop log after a bounded wait for the keeper's exit mark,
// and an excerpt of the in-flight child's captured stderr;
// and last whether its step tree was still running, which a loop killed from outside leaves behind.
// With a child in flight under a recorded trace id, it then hands that id to LoopSpec.OnStepOrphaned.
// It ends the detail with the note the hook returns.
// For a dead loop it then writes the stop as the loop's envelope under its recorded id, delivers it and retires the pid file.
// The teardown's mark writes no envelope and stays, so every invocation until the pair is removed stops the same way and spawns nothing.
// Another holder of the run lock makes the stop busy: nothing is written and the pid file stays for the next invocation to retry.
func deadLoopStop(ctx context.Context, spec *Spec, rec LoopPIDRecord, out io.Writer) int {
	teardown := rec.LoopID == TeardownLoopID
	cause := loopExitedCause
	detail := fmt.Sprintf("loop %s ended without an envelope; its output is in %s", rec.LoopID, spec.Loop.LogPath)
	if teardown {
		cause = DeliberateStopCause
		detail = "the pair's session end stopped the loop; no loop runs again until the pair is removed"
	} else {
		status, _ := readStatusFile(spec)
		inFlight := rec.hasChild()
		if inFlight {
			moved := status.CurrentProducer != "" && status.CurrentProducer != rec.CurrentProducer
			// The run's first write records no history entry.
			// A skip leaves the row it routed to still to be called, unless the same write ended or paused the run.
			// Any other move followed a finished row.
			movedInFlight := moved && (len(status.History) == 0 ||
				status.History[len(status.History)-1].Outcome == shedengine.OutcomeSkipped &&
					status.State != shedengine.StateDone && status.State != shedengine.StatePaused)
			trace := ""
			if rec.TraceID != "" {
				trace = " under trace " + rec.TraceID
			}
			switch {
			case movedInFlight:
				detail += fmt.Sprintf("; step %s was in flight%s", status.CurrentProducer, trace)
				if rec.CurrentProducer != "" {
					detail += fmt.Sprintf(", in a step child that started at %s and moved the status file to %s", rec.CurrentProducer, status.CurrentProducer)
				}
			case moved:
				from := ""
				if rec.CurrentProducer != "" {
					from = " started at " + rec.CurrentProducer
				}
				detail += fmt.Sprintf("; step child%s%s, finished a row and moved the status file to %s", trace, from, status.CurrentProducer)
			default:
				detail += fmt.Sprintf("; step %s was in flight%s", rec.CurrentProducer, trace)
			}
		}
		awaitLoopProcessExitMark(ctx, spec.Loop, rec.LoopID)
		cause = cmp.Or(lymEndCause(spec.Loop.LogPath, rec.LoopID), cause)
		detail += loopExitEvidence(spec.Loop, rec.LoopID, rec.BootID)
		if inFlight {
			if _, stderrPath := recordedStopFiles(spec.Loop, rec); stderrPath != "" {
				if excerpt := stderrExcerpt(stderrPath); excerpt != "" {
					detail += "; step stderr: " + excerpt
				}
			}
		}
		if killStepTree(rec) {
			detail += "; its step tree was still running and was killed"
		}
		if inFlight && rec.TraceID != "" && spec.Loop.OnStepOrphaned != nil {
			if note := spec.Loop.OnStepOrphaned(rec.TraceID); note != "" {
				detail += "; " + note
			}
		}
	}

	envelope, busy := loopExitStop(ctx, spec, rec, cause, detail)
	if busy || teardown {
		_, _ = out.Write(envelope)
		return 1
	}
	file := loopEnvelopeFile{LoopID: rec.LoopID, Envelope: envelope}
	if err := writeLoopEnvelopeFile(spec.Loop.EnvelopePath, rec.LoopID, envelope); err != nil {
		logger.Warn("shed: could not write the dead loop's envelope", "loop_id", rec.LoopID, "error", err.Error())
		// The pid file stays, so the next invocation finds this dead loop again.
		// A resume stop is re-stepped with no cap, so this one prints as a plain interrupted stop.
		_, _ = out.Write(withoutResumeStop(envelope))
		return 1
	}
	return deliverEnvelope(spec, out, file)
}

// withoutResumeStop returns the stop envelope with no resume_stop key on its loop object.
// An envelope that does not decode is returned as it is.
func withoutResumeStop(envelope []byte) []byte {
	var decoded map[string]any
	if err := json.Unmarshal(envelope, &decoded); err != nil {
		return envelope
	}
	if loop, ok := decoded["loop"].(map[string]any); ok {
		delete(loop, "resume_stop")
	}
	stripped, err := json.Marshal(decoded)
	if err != nil {
		return envelope
	}
	return append(stripped, '\n')
}

// loopExitedEarlyStop reports a loop the waiter spawned that exited before it recorded itself, as an interrupted stop with cause loop-exited.
// The cause is DeliberateStopCause or ResumeStopCause instead when the loop log marks a lym end as the loop's sender.
// Its detail names the loop log and how the loop ended, from the loop log.
// The waiter saw its own keeper exit, so the keeper's exit mark is already written and no wait for it is needed.
// It writes the run failed while the status file reads running, writes no loop envelope and leaves no pid file to retire.
func loopExitedEarlyStop(ctx context.Context, spec *Spec, loopID string, out io.Writer) int {
	detail := fmt.Sprintf("loop %s exited before it recorded itself; its output is in %s", loopID, spec.Loop.LogPath) + loopExitEvidence(spec.Loop, loopID, "")
	cause := cmp.Or(lymEndCause(spec.Loop.LogPath, loopID), loopExitedCause)
	envelope, _ := loopExitStop(ctx, spec, LoopPIDRecord{LoopID: loopID}, cause, detail)
	_, _ = out.Write(envelope)
	return 1
}

// loopExitStop writes failed over a run a gone loop left reading running and builds the interrupted envelope of that stop.
// cause is the stop's cause, loop-exited, DeliberateStopCause or ResumeStopCause;
// DeliberateStopCause sets the loop object's deliberate_stop, and ResumeStopCause its resume_stop.
// The teardown's mark has a way forward of its own, since no re-run steps such a run.
// A status file in any other state is left as it is and the stop is reported all the same.
// A failed write makes the stop a hard one.
// Its error names the write's error and ends with a way forward to the run's parent;
// loop.detail opens with that error.
// The envelope then carries no kind, so a driver hands the stop back instead of re-launching it.
// The interrupt hook gets cause and detail as the cause.
// It also gets the first trace file of the child rec records in flight.
// It gets the loop log when rec records no child in flight or that child has no trace file.
// loop.stderr_path names that child's captured stderr, and loop.trace_copy a copy of its trace files when it has any.
// With no child in flight both are empty.
// With a child in flight under a trace id it also keeps that child's interrupted record in the steps directory.
// It writes none when one exists.
// It reports busy, with the busy stop as its envelope, when another holder has the run lock; nothing is written then.
func loopExitStop(ctx context.Context, spec *Spec, rec LoopPIDRecord, cause, detail string) (envelope []byte, busy bool) {
	before, _ := readStatusFile(spec)
	producer := cmp.Or(before.CurrentProducer, rec.CurrentProducer)
	message, wayForward := interruptedError(spec.RunID, producer, cause)
	if rec.LoopID == TeardownLoopID {
		wayForward = "no re-run steps the run, since no loop runs until the pair is removed"
	}
	failed, err := shedengine.WriteFailedStop(shedengine.FailedStopRequest{
		StatusPath:     spec.StatusPath,
		LockPath:       spec.LockPath,
		StatusLockPath: spec.StatusLockPath,
		Error:          message,
		WayForward:     wayForward,
	})
	errText := message + "; way forward: " + wayForward
	unrecorded := err != nil
	if unrecorded {
		logger.Warn("shed: could not write the failed stop of a gone loop", "loop_id", rec.LoopID, "error", err.Error())
		errText = unrecordedStopError(spec, errText, err)
	}
	after, _ := readStatusFile(spec)
	obj := loopObject{
		FirstProducer:   rec.CurrentProducer,
		Stop:            LoopStopInterrupted,
		Detail:          detail,
		CurrentProducer: after.CurrentProducer,
		HistoryLength:   len(after.History),
		State:           string(after.State),
		PauseReason:     after.PauseReason,
		DeliberateStop:  cause == DeliberateStopCause,
		ResumeStop:      cause == ResumeStopCause,
	}
	if unrecorded {
		obj.Detail = "error: " + errText + "\n" + detail
	}
	obj.StatusMoved = rec.hasChild() && !rec.inFlightAt(after)
	if spec.Hooks.InterruptPolicyFor != nil {
		obj.InterruptPolicy = spec.Hooks.InterruptPolicyFor(after.CurrentProducer)
	}
	if rec.hasChild() {
		traceCopy, stderrPath := recordedStopFiles(spec.Loop, rec)
		obj.StderrPath = stderrPath
		if traceCopy != "" && copyTraceFiles(traceFilesOf(spec.Loop, rec.TraceID), traceCopy) {
			obj.TraceCopy = traceCopy
		}
	}

	var buf bytes.Buffer
	if failed.Busy {
		text := fmt.Sprintf("shedverbs: the run lock is held, so the dead loop of run %s is not yet stopped; way forward: re-run lym shed step %s --until-stop once the holder ends", spec.RunID, spec.RunID)
		// A busy stop stopped nothing, so it is no deliberate stop and no stop to resume.
		obj.Stop, obj.Detail, obj.DeliberateStop, obj.ResumeStop = LoopStopBusy, text, false, false
		step := map[string]any{"kind": KindBusy, "transient": "", "refusal": "", "run_id": spec.RunID, "trace_file": logger.TraceFile(), "envelope_path": ""}
		output.ErrFields(&buf, text, loopEnvelope(step, obj))
		return buf.Bytes(), true
	}

	friction := ""
	traceFile := spec.Loop.LogPath
	if rec.TraceID != "" && rec.hasChild() {
		if files := traceFilesOf(spec.Loop, rec.TraceID); len(files) > 0 {
			traceFile = files[0]
		}
	}
	if rec.LoopID != TeardownLoopID && spec.Hooks.AfterInterrupt != nil {
		friction = spec.Hooks.AfterInterrupt(ctx, producer, cause+": "+detail, traceFile)
	}
	// The in-flight child died before it wrote its record.
	// The stop keeps one under its trace id, as an interrupted child in the loop gets.
	if rec.LoopID != TeardownLoopID && rec.hasChild() && rec.TraceID != "" && spec.StepsDir != "" {
		if _, statErr := os.Stat(filepath.Join(spec.StepsDir, rec.TraceID+envelopeSuffix)); os.IsNotExist(statErr) {
			interruptedRecord(spec, rec.TraceID, errText, traceFile, friction)
		}
	}
	locations := StepLocations{TraceFile: logger.TraceFile(), FrictionDir: spec.FrictionDir, ScratchDir: spec.ScratchDir, TraceID: logger.TraceID(), RunID: spec.RunID}
	step := shortStepErrFields(stepErrFields(KindInterrupted, "", "", friction, locations), "")
	if unrecorded {
		step["kind"] = ""
	}
	output.ErrFields(&buf, errText, loopEnvelope(step, obj))
	return buf.Bytes(), false
}
