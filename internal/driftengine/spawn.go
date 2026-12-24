// spawn.go starts the detached capture child and probes the OS locks that show capture and compare activity.

package driftengine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// ErrBreakawayRefused marks a capture start Windows refused for breakaway when the caller admits no detached fallback.
var ErrBreakawayRefused = errors.New("drift: the capture start was refused breakaway")

// ErrChildQueued marks a capture start that stopped waiting while its child still queued for a gate slot.
// The child is left running, and the start returns its pid beside this error.
var ErrChildQueued = errors.New("drift: the capture child still waits for a gate slot")

// LastingFaultKey is the key the capture child sets true in its JSON error envelope.
// It marks an error that a fresh start in the same directory cannot change.
// One example is a cwd its worktree does not resolve from.
const LastingFaultKey = "lasting_fault"

// childErrorMaxRunes bounds the child's error text a start failure carries, so a halt stays one readable line.
const childErrorMaxRunes = 400

// captureStarts is how many children a capture start starts before a missed start window is an error.
const captureStarts = 2

// Base and ceiling of the wait between checks of a child queued for a gate slot.
const (
	slotQueueWaitBase    = time.Second
	slotQueueWaitCeiling = 30 * time.Second
)

// maxQueueReadFailures is how many reads of the gate wait records may fail in a row.
// After that many, a child seen queued reads as no longer queued.
const maxQueueReadFailures = 3

// childSpawn is one start of the capture child: its arguments, its directory, its log,
// and whether it leaves the caller's job object.
type childSpawn struct {
	argv []string
	dir  string
	log  *os.File
	// breakaway is true for a start that leaves the caller's job object, false for a plain detached start.
	breakaway bool
}

// spawnedChild is a started capture child.
type spawnedChild struct {
	pid int
	// exited is closed when the child process has ended.
	exited <-chan struct{}
}

// SpawnRequest holds the told values one capture child start is made from.
type SpawnRequest struct {
	// Executable is the lym binary the child runs.
	Executable string
	// AnchorDir is the absolute anchored directory the child runs in.
	// The child must not run from another directory: its `lym` verbs would refuse it.
	AnchorDir string
	// Paths are the drift paths of the task's anchor root.
	Paths Paths
	// RunProcDir and Owner locate the run's process records, where the child is registered.
	RunProcDir string
	Owner      string
	// WaitDir is the worktree's gate wait directory, where the child's wait record shows while it queues for a gate slot.
	// Empty, no child is seen queued.
	WaitDir string
	// FallbackDetach retries a start Windows refused for breakaway as a plain detached start.
	// The caller then lives only as long as its shell's job.
	// Unset, a refused start returns ErrBreakawayRefused.
	FallbackDetach bool
	// RecordWait is the start window while no gate wait record names the child.
	// It bounds how long a capture start waits for the child's running record.
	RecordWait time.Duration
	// Poll is the interval at which a capture start reads the capture record.
	Poll time.Duration
	// QueueCap is the longest a capture start waits for a child that stays queued for a gate slot.
	// Zero waits for as long as the child stays queued.
	QueueCap time.Duration

	// spawn starts the child; nil starts the real command.
	spawn func(childSpawn) (spawnedChild, error)
	// breakawayRefused classifies a start error; nil uses the default check.
	breakawayRefused func(error) bool
	// end ends the capture child of the told pid and the processes below it; nil ends it through the run's process records.
	end func(pid int) error
	// onQueueRead, when set, is told each read of the gate wait records:
	// whether the child reads as queued, and the error of the read.
	onQueueRead func(queued bool, err error)
	// queueWaitBase, when non-zero, replaces the default first wait before a queued child's next check.
	queueWaitBase time.Duration
}

// StartCapture starts the capture child of `SpawnRequest.Executable`, detached, in `SpawnRequest.AnchorDir`.
// It returns the child's pid, or 0 when no child was started.
// On success the pid comes back once the capture record carries it, in any state.
// The child writes that record only after its precondition holds under the capture lock,
// so a run must not move on before the record carries the pid.
// The capture lock must not be held.
// The child queues for a gate slot before it takes the lock.
// A child still queued when `SpawnRequest.QueueCap` has run out is left running,
// and its pid comes back with `ErrChildQueued`.
// A child that misses its start window is ended, so it cannot act after the caller has moved on,
// and a fresh child may replace it.
func StartCapture(req SpawnRequest) (int, error) {
	held, err := ProbeLock(req.Paths.CaptureLock)
	if err != nil {
		return 0, err
	}
	if held {
		return 0, lockHeldRefusal(req.Paths.CaptureLock)
	}

	if err := os.MkdirAll(req.Paths.LogsDir, 0o755); err != nil {
		return 0, fmt.Errorf("drift: create the log directory: %w", err)
	}
	childLog := logPathFor(req.Paths.LogsDir, "capture-child", time.Now())
	logFile, err := os.OpenFile(childLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, fmt.Errorf("drift: open the capture child log: %w", err)
	}
	defer logFile.Close()

	argv := []string{req.Executable, "drift", "capture-child"}
	for start := 1; ; start++ {
		child, err := req.startDetached(argv, logFile)
		if err != nil {
			return 0, err
		}
		logger.Info("drift: capture child spawned", "pid", child.pid, "executable", req.Executable, "log", childLog, "start", start)
		if err := runproc.Register(req.RunProcDir, req.Owner, runproc.ChildRecord(child.pid, runproc.RoleCapture, argv)); err != nil {
			logger.Warn("drift: registering the capture child failed", "pid", child.pid, "error", err.Error())
		}

		switch awaitStart(req, child) {
		case startRecorded:
			return child.pid, nil
		case startExited:
			return child.pid, startFailure(req, childLog, "ended before it recorded its start")
		case startQueued:
			return child.pid, fmt.Errorf("%w after %s", ErrChildQueued, req.QueueCap)
		}
		missed := "did not record its start within " + req.RecordWait.String()
		if err := req.endChild(child.pid); err != nil {
			return child.pid, startFailure(req, childLog, fmt.Sprintf("%s, and ending it failed: %v", missed, err))
		}
		// While it is being ended, the child may record its start and move the baseline.
		// A fresh child would then capture over it.
		if rec, found, err := ReadCapture(req.Paths); err == nil && found && rec.Pid == child.pid {
			return child.pid, startFailure(req, childLog, fmt.Sprintf("was ended after its start window of %s ran out, and recorded its start as it ended", req.RecordWait))
		}
		if start == captureStarts {
			return child.pid, startFailure(req, childLog, fmt.Sprintf("%s on each of %d starts, and each was ended", missed, captureStarts))
		}
		logger.Warn("drift: the capture child missed its start window and was ended; starting a fresh child", "pid", child.pid, "window", req.RecordWait.String(), "log", childLog)
	}
}

// startDetached starts the child so it leaves the caller's job object.
// A start Windows refuses for breakaway is started plain detached when FallbackDetach is set.
// Otherwise it returns an error wrapping ErrBreakawayRefused.
func (r SpawnRequest) startDetached(argv []string, log *os.File) (spawnedChild, error) {
	child, err := r.startChild(childSpawn{argv: argv, dir: r.AnchorDir, log: log, breakaway: true})
	if err != nil && r.refusedBreakaway(err) {
		if !r.FallbackDetach {
			return spawnedChild{}, fmt.Errorf("%w: %v", ErrBreakawayRefused, err)
		}
		logger.Warn("drift: the capture child was refused breakaway, so it lives only as long as the shell's job", "error", err.Error())
		child, err = r.startChild(childSpawn{argv: argv, dir: r.AnchorDir, log: log})
	}
	if err != nil {
		return spawnedChild{}, fmt.Errorf("drift: start the capture child: %w", err)
	}
	return child, nil
}

// startEnd is how a capture start's wait for the child's running record ended.
type startEnd int

const (
	// startRecorded is a capture record that carries the child's pid.
	startRecorded startEnd = iota
	// startExited is a child that ended before that record.
	startExited
	// startMissed is a start window that ran out while the child was neither recorded nor queued for a gate slot.
	startMissed
	// startQueued is a child still queued for a gate slot once the queue cap has run out.
	startQueued
)

// awaitStart reports how the wait for the child's start ended.
// A capture record that carries the child's pid counts as the start, in any state.
// A child queued for a gate slot keeps the wait open past `SpawnRequest.RecordWait`,
// and once it leaves the queue, `SpawnRequest.RecordWait` applies again.
// With `SpawnRequest.QueueCap` set, a child still queued when it has run out ends the wait as queued.
// A child that exits before its record ends the wait as exited,
// and a child neither recorded nor queued when `SpawnRequest.RecordWait` has run out ends it as missed.
// A failed read of the gate wait records keeps the last answer,
// and counts as not queued after `maxQueueReadFailures` reads in a row.
func awaitStart(req SpawnRequest, child spawnedChild) startEnd {
	recorded := func() bool {
		rec, found, err := ReadCapture(req.Paths)
		return err == nil && found && rec.Pid == child.pid
	}
	window := time.NewTimer(req.RecordWait)
	defer window.Stop()

	readFailures := 0
	queuedNow := func(previous bool) bool {
		queued, err := req.queuedForSlot(child.pid, previous)
		if err == nil {
			readFailures = 0
			return queued
		}
		readFailures++
		if readFailures == 1 {
			logger.Warn("drift: reading the gate wait records failed", "dir", req.WaitDir, "error", err.Error())
		}
		return queued && readFailures < maxQueueReadFailures
	}

	var queueWait, queuedFor time.Duration
	for {
		if recorded() {
			return startRecorded
		}
		var poll <-chan time.Time
		if queueWait == 0 {
			poll = time.After(req.Poll)
		}
		select {
		case <-poll:
			if queuedNow(false) {
				queueWait = req.nextQueueWait(0, queuedFor)
				window.Reset(queueWait)
			}
		case <-child.exited:
			if recorded() {
				return startRecorded
			}
			return startExited
		case <-window.C:
			switch {
			case recorded():
				return startRecorded
			case queuedNow(queueWait > 0):
				queuedFor += queueWait
				if req.QueueCap > 0 && queuedFor >= req.QueueCap {
					return startQueued
				}
				queueWait = req.nextQueueWait(queueWait, queuedFor)
				window.Reset(queueWait)
			case queueWait > 0:
				queueWait = 0
				window.Reset(req.RecordWait)
			default:
				return startMissed
			}
		}
	}
}

// queuedForSlot reports whether a live gate wait record in WaitDir names pid.
// A read that fails returns previous, the answer of the last check, with the error.
func (r SpawnRequest) queuedForSlot(pid int, previous bool) (bool, error) {
	if r.WaitDir == "" {
		return false, nil
	}
	queued := previous
	waits, err := gateslot.ReadWaits(r.WaitDir)
	if err == nil {
		queued = slices.ContainsFunc(waits, func(wait gateslot.Wait) bool { return wait.PID == pid })
	}
	if r.onQueueRead != nil {
		r.onQueueRead(queued, err)
	}
	return queued, err
}

// nextQueueWait returns the wait before the next check of a queued child that has been waited for queuedFor so far.
// After no previous wait it is the base; otherwise it is double the previous, up to the ceiling.
// A non-zero QueueCap cuts it to what is left of the cap, so the checks sum to the cap and no further.
func (r SpawnRequest) nextQueueWait(previous, queuedFor time.Duration) time.Duration {
	next := slotQueueWaitBase
	switch {
	case previous > 0:
		next = min(2*previous, slotQueueWaitCeiling)
	case r.queueWaitBase > 0:
		next = r.queueWaitBase
	}
	if r.QueueCap > 0 {
		next = min(next, r.QueueCap-queuedFor)
	}
	return next
}

// endChild ends the capture child of pid, registered under the run's owner, and the processes below it.
// Other capture children of the same owner are left running.
func (r SpawnRequest) endChild(pid int) error {
	if r.end != nil {
		return r.end(pid)
	}
	_, err := runproc.EndRecord(r.RunProcDir, r.Owner, pid, os.Getpid())
	return err
}

// startFailure builds the error of a capture child that did not record its start, carrying the error its log ends on.
// With FallbackDetach set, the error names the way forward.
// For an error the child marked lasting, it offers no fresh capture, which would end the same way.
// Without FallbackDetach, the error names the child's log alone.
func startFailure(req SpawnRequest, childLog, what string) error {
	report := readChildReport(childLog)
	event := "drift: the capture child " + what
	if report.text != "" {
		event += ": " + report.text
	}
	switch {
	case !req.FallbackDetach:
		return childNoRecordError{text: fmt.Sprintf("%s; its log is %s", event, childLog), lasting: report.lasting}
	case report.lasting:
		return childNoRecordError{text: fmt.Sprintf("%s; lym drift capture again starts the child the same way and cannot change this error; way forward: lym drift defer followed by lym loom resume, or a fix of the error's cause; its log is %s", event, childLog), lasting: true}
	}
	return childNoRecordError{text: fmt.Sprintf("%s; way forward: read %s, then, once lym drift status shows the capture lock free, run lym drift capture again, or lym drift defer followed by lym loom resume", event, childLog)}
}

// childReport is the failure the capture child's log records.
type childReport struct {
	// text is the child's error on one line, bounded in length; empty when the log holds no error envelope.
	text string
	// lasting is true when the child set the `lasting_fault` key of its error envelope.
	lasting bool
}

// readChildReport reads the last JSON error envelope of the capture child's log.
// It returns an empty report when the log holds no such envelope or cannot be read.
func readChildReport(childLog string) childReport {
	data, err := os.ReadFile(childLog)
	if err != nil {
		return childReport{}
	}
	var report childReport
	for _, line := range strings.Split(string(data), "\n") {
		var envelope map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &envelope) != nil || envelope["ok"] != false {
			continue
		}
		if text, ok := envelope["error"].(string); ok {
			report = childReport{text: boundOneLine(text, childErrorMaxRunes), lasting: envelope[LastingFaultKey] == true}
		}
	}
	return report
}

// childNoRecordError is a started capture child that did not record its start.
type childNoRecordError struct {
	text string
	// lasting is true when the child marked its error as one a fresh start cannot change.
	lasting bool
}

func (e childNoRecordError) Error() string { return e.text }

// startChild starts the child that spec describes and returns it.
func (r SpawnRequest) startChild(spec childSpawn) (spawnedChild, error) {
	if r.spawn != nil {
		return r.spawn(spec)
	}
	cmd := exec.Command(spec.argv[0], spec.argv[1:]...)
	cmd.Dir = spec.dir
	cmd.Stdout, cmd.Stderr = spec.log, spec.log
	if spec.breakaway {
		proc.DetachBreakaway(cmd)
	} else {
		proc.Detach(cmd)
	}
	if err := cmd.Start(); err != nil {
		return spawnedChild{}, err
	}
	pid := cmd.Process.Pid
	exited := make(chan struct{})
	go func() {
		waitErr := cmd.Wait()
		logger.Info("drift: capture child exited", "pid", pid, "error", errorText(waitErr))
		close(exited)
	}()
	return spawnedChild{pid: pid, exited: exited}, nil
}

// refusedBreakaway reports whether err is a start refused for breakaway.
func (r SpawnRequest) refusedBreakaway(err error) bool {
	if r.breakawayRefused != nil {
		return r.breakawayRefused(err)
	}
	return proc.IsBreakawayRefused(err)
}

// CaptureJobName returns the Windows job-object name of a worktree's capture.
// The name is "lym-drift-capture-" followed by a hex hash of the worktree root.
func CaptureJobName(worktreeRoot string) string {
	sum := sha256.Sum256([]byte(worktreeRoot))
	return "lym-drift-capture-" + hex.EncodeToString(sum[:8])
}

// ProbeLock reports whether the OS lock at path is held, and leaves no lock taken.
// A missing lock file or directory reads as not held and creates nothing.
func ProbeLock(path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("drift: probe %s: %w", filepath.Base(path), err)
	}
	probe, taken, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		return false, err
	}
	if !taken {
		return true, nil
	}
	return false, probe.Release()
}

// Active reports whether a capture or a compare is running or queued for a slot.
func Active(p Paths) (bool, error) {
	for _, path := range []string{p.CaptureMarker, p.CaptureLock, p.CompareMarker} {
		held, err := ProbeLock(path)
		if err != nil || held {
			return held, err
		}
	}
	return false, nil
}
