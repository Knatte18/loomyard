// loop.go implements step's --until-stop mode: the loop that runs one child step after another and returns at the first stop.
// It declares the loop's arming (LoopSpec), the child seam, the closed stop vocabulary and runLoop.
// The envelope the loop prints, and the arming refusal of the --until-stop invocation itself, live in loopenvelope.go.

package shedverbs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// UntilStopFlag is the name of step's flag that runs steps in a loop until a stop.
const UntilStopFlag = "until-stop"

// ArbiterAttemptFlag is the name of step's flag that names the arbiter attempt the waiter consumes before it starts the loop.
const ArbiterAttemptFlag = "arbiter-attempt"

// LoopDetachedFlag is the name of step's hidden flag that marks the loop process itself and carries its loop id.
// It only selects runLoop in the process the loop's keeper started.
// The loop refuses to step over a dead loop's record whatever process it runs in.
const LoopDetachedFlag = "loop-detached"

// LoopKeeperFlag is the name of step's hidden flag that marks the loop's keeper and carries the loop id.
// The keeper is the detached process the waiter spawns: it starts the loop process and records how that process ended.
const LoopKeeperFlag = "loop-keeper"

// LoopSpec is the told arming of step's --until-stop mode.
// Every path is told by the arming module; the loop reads and copies only the paths it is handed.
// A zero EnvelopePath means the recipe arms no loop.
type LoopSpec struct {
	// LockPath is the loop's liveness lock.
	LockPath string
	// PIDPath is the loop's pid record.
	PIDPath string
	// LogPath is the file a child's stdout is appended to.
	LogPath string
	// EnvelopePath is the file the loop's final envelope is written to.
	EnvelopePath string
	// JobName is the Windows job-object name of the loop.
	JobName string
	// StopFiles names the two files a step keeps for the driver: the copy of the step's trace and the step's captured stderr.
	StopFiles func(traceID string) (traceCopy, stderr string)
	// TraceFiles lists the trace files of the child that ran under traceID, oldest first.
	TraceFiles func(traceID string) ([]string, error)
	// LoopTraceFile names the loop process's own trace file, which holds a child start's failure and is the trace file of an interrupted stop whose child left no trace file and no stderr; nil names none.
	LoopTraceFile func() string
	// Runner starts a child step; nil selects the production runner, which ties the child to the loop.
	Runner ChildRunner
	// ReadStatus is the read of the status file at the top of each iteration; nil selects readStatusAt.
	// It reports found false with a nil error for an absent file.
	ReadStatus func(statusPath, statusLockPath string) (shedengine.Status, bool, error)
	// Executable is the program a child runs, and the program the loop's keeper and the loop process itself are.
	Executable string
	// Dir is the working directory the loop's keeper starts in, and the loop with it; empty keeps the caller's.
	Dir string
	// ChildFlags are the step flags every child of the loop carries.
	// The keeper and the loop process carry them too, so each arms from the same flags.
	ChildFlags []string
	// Now is the loop's clock; nil selects time.Now.
	Now func() time.Time
	// IdleTimeout is the window after which a child showing no activity is killed; zero disarms the watchdog.
	IdleTimeout time.Duration
	// Activity reports the newest agent activity of the run, and false when it knows of none.
	Activity func() (time.Time, bool, error)
	// Awake reports the time the machine has been awake since an origin of its own, which the watchdog reads against Now to see a sleep; nil selects pauserecord.MonotonicAwake().
	Awake func() time.Duration
	// Pause reports what the pause record says about the run at now; nil never covers.
	// While it reports the run covered the watchdog never kills the child, and its covered intervals do not count as idle time.
	Pause func(now time.Time) (pauserecord.Coverage, error)
	// OnWatchdogKill runs once after the watchdog killed a child, before the loop reads back what the child left, and returns a note the interrupted cause ends with; nil is skipped.
	OnWatchdogKill func(kill WatchdogKill) string
	// OnStepOrphaned runs for a step whose process is gone without an envelope and that the watchdog did not kill.
	// It runs once per such child the loop reads back, and once for the step a panic or a dead loop leaves in flight.
	// It gets the step's trace id.
	// It returns a note the interrupted cause ends with, naming what it did with the runs the step left.
	// A nil hook is skipped, and so is an empty note.
	OnStepOrphaned func(traceID string) string
	// ReconcileOrphanedSteps runs once in the loop before its first child, whatever the status file reads.
	// No step of the run is in flight then.
	// It settles what every earlier step whose process is gone left behind.
	// It reads that from what those steps left, not from how the last stop was recorded.
	// It returns a note for the loop log naming what it did; a nil hook is skipped, and an empty note writes nothing.
	ReconcileOrphanedSteps func() string
	// OnStart runs once in runLoop after the pid file is written and the start is logged, and before the first step; nil is skipped.
	// A loop that refuses before its first step never runs it.
	// The loop's keeper also runs it once after it has started the loop process, whether or not that loop then refuses;
	// only the loop's own run is skipped on a refusal.
	// A loop that runs in its waiter's process never runs it, since that process is registered already as what it is.
	OnStart func()
	// OnExit runs once in runLoop after the stop is final, with the stop and the status file as it then reads, and before the envelope is written; nil is skipped.
	// A loop that refuses before its first step, or that a terminating signal ends while it steps, never runs it.
	OnExit func(stop LoopStop, st shedengine.Status)
	// OnWake runs on every wake of the child watch; nil is skipped.
	// With a zero IdleTimeout and OnWake set, the watch runs without ever killing the child.
	OnWake func()
	// Delivered is the path of the delivered record of a loop id, where a retired envelope of that loop lands.
	Delivered func(loopID string) string
	// Spawn starts the loop's keeper with the given command line after the executable.
	// It returns a channel closed when the keeper exits; nil selects spawnLoop, or the in-process loop under InProcess.
	Spawn func(argv []string) (<-chan struct{}, error)
	// InProcess runs a loop the waiter starts in the waiter's own process, with no keeper and no loop process.
	// It suits a waiter that is itself a detached process of the run, which the run's ends signal as they would the loop.
	// Such a loop and its waiter end together, so a loop the waiter finds already running is still adopted and waited on.
	// It is not for Windows, where releasing the loop's named job ends the process that holds it.
	InProcess bool
	// Watch reports file events in dir for the named entries through the channel it returns, with the function that stops watching; nil selects fswatch.
	// An error makes the waiter poll on its timer alone.
	Watch func(dir string, names ...string) (<-chan struct{}, func(), error)
	// Sleep waits for the given duration, and replaces the waiter's timer wait when set.
	Sleep func(ctx context.Context, delay time.Duration) error
	// BeatPath is the file the waiter rewrites at its start and at each wake, so its modification time shows a waiter alive.
	// Empty writes no beat.
	BeatPath string
	// Signals reports the terminating signals the loop receives through the channel it returns, with the function that stops reporting; nil selects SIGINT, SIGTERM and SIGHUP through os/signal.
	Signals func() (<-chan os.Signal, func())
	// Raise ends the loop process by sig once the loop has recorded it in the loop log; nil restores sig's default action and sends it to the process again, and exits with status 128 plus sig's number if the process outlives a second.
	Raise func(sig os.Signal)
	// EndedBy names the lym end of the run's processes that signalled the loop.
	// It reports false when no such end named the loop, and nil reports false.
	// The loop's mark of a terminating signal names that sender, or says the signal came from outside lym's ends.
	EndedBy func() (LoopEnder, bool)
	// LockGrace is how long the loop waits for the loop lock before it ends without an envelope.
	// Zero selects the default of a few seconds.
	LockGrace time.Duration
	// BootID reports the id of the machine's current boot, and false when it cannot tell; nil selects proc.BootID.
	BootID func() (string, bool)
	// LeavesToDriver reports whether the run's driver settles a failure of class itself, so the loop makes no re-step of it.
	// Nil re-steps every transient class.
	LeavesToDriver func(class shedengine.TransientClass) bool
}

// LoopEnder names a lym end of the run's processes that signalled a loop.
type LoopEnder struct {
	// By names the ending process.
	By string
	// Resumes is true when the end leaves the run to its next driver, which re-steps it as after a pause.
	Resumes bool
}

// ChildRequest is everything a ChildRunner needs to start one child step.
type ChildRequest struct {
	// Argv is the command line, the executable first.
	Argv []string
	// Env is the child's whole environment.
	Env []string
	// Dir is the child's working directory; empty means the loop's own.
	Dir string
	// Stdout receives the child's standard output.
	Stdout io.Writer
	// StderrPath is the file the child's standard error is captured into.
	StderrPath string
}

// Child is a running child step.
type Child interface {
	// Wait waits for the child to exit and reports how it ended.
	Wait() error
	// Quit asks the child alone to dump its goroutines.
	Quit() error
	// Kill kills the child with its descendants.
	Kill() error
	// Record identifies the child's process tree.
	Record() proc.TreeRecord
}

// ChildRunner starts one child step.
type ChildRunner func(ctx context.Context, req ChildRequest) (Child, error)

// LoopStop is why the loop stopped.
type LoopStop string

const (
	// LoopStopHalted means the run halted: blocked, awaiting, done or paused by request.
	LoopStopHalted LoopStop = "halted"
	// LoopStopCondition means a pause_before or pause_after condition fired.
	LoopStopCondition LoopStop = "stop-condition"
	// LoopStopError means a step ended in an error.
	LoopStopError LoopStop = "error"
	// LoopStopInterrupted means a child ended without an envelope.
	LoopStopInterrupted LoopStop = "interrupted"
	// LoopStopBusy means another holder owns the run, so the loop wrote and decided nothing.
	LoopStopBusy LoopStop = "busy"
)

// DeliberateStopCause is the cause of an interrupted stop whose loop lym ended on purpose.
// A cancel, a teardown or a hand-over to another machine ends a loop that way.
const DeliberateStopCause = "loop-ended-by-lym"

// ResumeStopCause is the cause of an interrupted stop whose loop lym ended for the run's next driver to resume.
// The stop of a driving daemon that is no cancel and no hand-over ends a loop that way.
const ResumeStopCause = "loop-ended-by-lym-for-resume"

// loopExitedCause is the cause of an interrupted stop whose loop is gone without an envelope.
// No lym end signalled such a loop.
const loopExitedCause = "loop-exited"

// endedByLymMarkText opens the sender clause of a signal mark when a lym end signalled the loop.
// The name of the ending process follows it.
const endedByLymMarkText = " from lym's end of the run's processes by "

// resumedByLymMarkText opens the sender clause of a signal mark for a lym end the run's next driver resumes.
// The name of the ending process follows it.
const resumedByLymMarkText = " from lym's end of the run's processes for its next driver to resume, by "

// outsideLymMarkText is the sender clause of the signal mark of a loop that no lym end of the run's processes named.
const outsideLymMarkText = " from a sender outside lym's ends of the run's processes, as the host, the operator or a stray kill,"

// childResult is what one child iteration left behind.
// It holds the step's full envelope and the path it was read from, or the cause the child is reported interrupted for when it left none.
type childResult struct {
	traceID string
	full    map[string]any
	path    string
	cause   string
	// note is a line the stop's detail carries, such as what the watchdog saw.
	note string
	// statusStop is set when the iteration stopped on its status read, and statusErr is that read's error, nil for an absent file.
	statusStop bool
	statusErr  error
}

// ok reports whether the iteration produced a success envelope.
func (r childResult) ok() bool {
	succeeded, _ := r.full["ok"].(bool)
	return r.full != nil && succeeded
}

// runLoop is the loop, run in a detached process of its own or in its waiter's.
// It holds the loop lock and the named job for its life and records itself in the pid file.
// It runs child steps until one stops the run, writes the loop's one envelope under loopID and prints it on out.
// It returns the stop step's exit code.
// argv is the child's command line after the executable, the loop's own without the flag that selects the loop.
// A transient error gets one immediate re-step, unless LoopSpec.LeavesToDriver claims its class.
// An error or interrupted stop on a run still reading running writes it failed.
// When that write fails, the envelope's error names the write's error, the status file and the loop log,
// and it ends with a way forward to the run's parent.
// The envelope then carries no kind and no transient class, so a driver hands the stop back instead of re-launching it.
// The exception is a stop on the status read at an iteration's top, absent or unreadable: nothing can be written without destroying the evidence, so the file is left as found.
// A read error that is not a decode failure gets the same one re-step, as a re-read.
// LoopSpec.OnStart runs once in the loop after the start is logged and before the first step.
// LoopSpec.OnExit runs once at every stop kind but a terminating signal's while the loop steps, after the stop is final and before the envelope is written.
// A loop that cannot take the lock within the grace period, or that finds the teardown's mark, an undelivered envelope or a dead loop's pid file, returns 1 at once, before any step and without an envelope.
// It marks the reason in the loop log, as it marks a failed write of its envelope.
// The pid file records the boot the loop started in, by LoopSpec.BootID.
// A terminating signal is recorded in the loop log and then ends the process without an envelope, for the waiter's dead-loop stop to report;
// the loop writes no failed stop and runs no interrupt hook once it has seen the signal.
// It first waits for a signal that a lym end has named it in but not yet delivered.
// A panic outside the stepping, in a hook or in the code after it, is not recovered and also ends the loop without an envelope.
func runLoop(ctx context.Context, spec *Spec, loopID string, argv []string, out io.Writer) int {
	loop := spec.Loop
	stopRecordingSignals, endedBySignal := recordTerminatingSignals(loop, loopID)
	defer stopRecordingSignals()
	if err := os.MkdirAll(filepath.Dir(loop.LockPath), 0o755); err != nil {
		return endWithoutEnvelope(loop, loopID, "could not create its directory: "+err.Error())
	}
	lockGrace := loop.LockGrace
	if lockGrace == 0 {
		lockGrace = loopLockGrace
	}
	held, locked, err := lock.AcquireWriteLockWithin(loop.LockPath, lockGrace)
	if err != nil || !locked {
		reason := "could not take the loop lock, so another loop owns the run"
		if err != nil {
			reason += ": " + err.Error()
		}
		return endWithoutEnvelope(loop, loopID, reason)
	}
	defer held.Release()

	if refusal := loopStartRefusal(loop); refusal != "" {
		return endWithoutEnvelope(loop, loopID, "refuses to step: "+refusal)
	}
	if loop.JobName != "" {
		release, err := proc.HoldNamedJob(loop.JobName)
		if err != nil {
			logger.Warn("shed: loop could not hold its named job", "loop_id", loopID, "job", loop.JobName, "error", err.Error())
		} else {
			defer func() { _ = release() }()
		}
	}

	first, _ := readStatusFile(spec)
	bootID, _ := currentBootID(loop)
	pid := LoopPIDRecord{LoopID: loopID, Loop: proc.SelfRecord(), BootID: bootID, CurrentProducer: first.CurrentProducer, HistoryLength: len(first.History)}
	if err := WriteLoopPIDRecord(loop.PIDPath, pid); err != nil {
		return endWithoutEnvelope(loop, loopID, "could not write its pid file: "+err.Error())
	}
	logger.Info("shed: loop started", "loop_id", loopID, "pid", pid.Loop.PID)
	if loop.OnStart != nil {
		loop.OnStart()
	}
	obj := loopObject{FirstProducer: first.CurrentProducer}
	if loop.ReconcileOrphanedSteps != nil {
		if note := loop.ReconcileOrphanedSteps(); note != "" {
			appendLoopLogMark(loop.LogPath, loopLogMark(loopID, reconciledStepsMarkText+note))
		}
	}
	run := stepUntilStop(ctx, spec, loopID, argv, &pid, first, &obj)
	if endedBySignal() {
		return 1
	}
	res, before, stop, lastKnown, stopReason := run.res, run.before, run.stop, run.lastKnown, run.stopReason

	var (
		errText   string
		transient string
		refusal   string
		traceFile string
	)
	interrupted := stop == LoopStopInterrupted
	unrecorded := false
	switch stop {
	case LoopStopInterrupted:
		// A child that skipped gated rows moved the run on before it died, so the status file names the row it died in.
		if after, found := readStatusFile(spec); found && !res.statusStop && after.CurrentProducer != "" {
			lastKnown = after.CurrentProducer
		}
		message, wayForward := interruptedError(spec.RunID, lastKnown, res.cause)
		errText = message + "; way forward: " + wayForward
		if res.statusStop {
			errText = fmt.Sprintf("%s; status file %s, loop log %s; %s", message, spec.StatusPath, loop.LogPath, statusStopWayForward(spec, res.statusErr))
			traceFile = loop.LogPath
		} else {
			traceFile = interruptedTraceFile(loop, res.traceID)
		}
		if traceFile == "" && loop.LoopTraceFile != nil {
			traceFile = loop.LoopTraceFile()
		}
	case LoopStopError, LoopStopBusy:
		errText, _ = res.full["error"].(string)
		transient, _ = res.full["transient"].(string)
		refusal, _ = res.full["refusal"].(string)
	}

	if (stop == LoopStopError || stop == LoopStopInterrupted) && !res.statusStop {
		failed, err := shedengine.WriteFailedStop(shedengine.FailedStopRequest{
			StatusPath:     spec.StatusPath,
			LockPath:       spec.LockPath,
			StatusLockPath: spec.StatusLockPath,
			Error:          errText,
			Transient:      shedengine.TransientClass(transient),
			Refusal:        shedengine.RefusalKind(refusal),
		})
		if err != nil {
			logger.Warn("shed: loop could not write the failed stop", "error", err.Error())
			errText = unrecordedStopError(spec, errText, err)
			unrecorded = true
			transient = ""
		} else if failed.Busy {
			stop = LoopStopBusy
		}
	}
	// The hook runs after the failed write, so it reads the status the stop leaves.
	if interrupted {
		friction := ""
		if spec.Hooks.AfterInterrupt != nil {
			friction = spec.Hooks.AfterInterrupt(ctx, lastKnown, res.cause, traceFile)
		}
		res.full, res.path = interruptedRecord(spec, res.traceID, errText, traceFile, friction)
	}
	// A stop the status file does not record leaves the envelope with no kind, transient class or refusal kind:
	// every driver hands such a stop back and never re-launches it over a status file that may still read running.
	// The step record already on disk keeps its kind.
	if unrecorded && res.full != nil {
		res.full["kind"] = ""
		res.full["transient"] = ""
		res.full["refusal"] = ""
	}
	logger.Info("shed: loop stop", "stop", string(stop), "steps", obj.Steps, "trace_id", res.traceID, "error", errText)

	after, _ := readStatusFile(spec)
	if loop.OnExit != nil {
		loop.OnExit(stop, after)
	}
	obj.Stop = stop
	obj.CurrentProducer = after.CurrentProducer
	obj.HistoryLength = len(after.History)
	obj.State = string(after.State)
	obj.HandBack = spec.handsBack(after)
	obj.RestepHold = spec.restepHolds(after)
	obj.PauseReason = after.PauseReason
	obj.StatusMoved = before.CurrentProducer != after.CurrentProducer || len(before.History) != len(after.History)
	if spec.Hooks.InterruptPolicyFor != nil {
		obj.InterruptPolicy = spec.Hooks.InterruptPolicyFor(after.CurrentProducer)
	}

	files := traceFilesOf(loop, res.traceID)
	traceCopy, stderrPath := "", ""
	if loop.StopFiles != nil {
		traceCopy, stderrPath = loop.StopFiles(res.traceID)
	}
	obj.StderrPath = stderrPath
	if copyTraceFiles(files, traceCopy) {
		obj.TraceCopy = traceCopy
	}

	detailFiles := files
	if obj.State == string(shedengine.StateDone) || stop == LoopStopCondition || obj.State == string(shedengine.StatePaused) {
		detailFiles = nil
	}
	obj.Detail = stopDetail(errText, stopReason, transient, res.note, detailFiles)

	var buf bytes.Buffer
	var code int
	if res.ok() {
		code = output.Ok(&buf, loopEnvelope(shortStepEnvelope(res.full, res.path), obj))
	} else {
		code = output.ErrFields(&buf, errText, loopEnvelope(shortStepErrFields(res.full, res.path), obj))
	}
	if endedBySignal() {
		return 1
	}
	if err := writeLoopEnvelopeFile(loop.EnvelopePath, loopID, buf.Bytes()); err != nil {
		logger.Warn("shed: loop could not write its envelope", "path", loop.EnvelopePath, "error", err.Error())
		appendLoopLogMark(loop.LogPath, loopLogMark(loopID, "could not write its envelope: "+err.Error()))
	} else if err := os.Remove(loop.PIDPath); err != nil {
		logger.Warn("shed: loop could not remove its pid file", "path", loop.PIDPath, "error", err.Error())
	}
	_, _ = out.Write(buf.Bytes())
	return code
}

// steppedRun is where the loop's stepping stopped: the stop step's result, the status file read before that step, the stop, the row last known to be current and a halted stop's reason.
type steppedRun struct {
	res        childResult
	before     shedengine.Status
	stop       LoopStop
	lastKnown  string
	stopReason string
}

// stepUntilStop runs child steps from the status file first read until one stops the run, writing each child's start and exit into pid and counting the steps and a re-step into obj.
// A panic while stepping is recovered as an interrupted stop with the cause loop-panicked: <value>, after the in-flight child's step tree is killed, so the loop still writes its envelope.
// The cause then ends with the note LoopSpec.OnStepOrphaned returns for that child.
func stepUntilStop(ctx context.Context, spec *Spec, loopID string, argv []string, pid *LoopPIDRecord, first shedengine.Status, obj *loopObject) (run steppedRun) {
	loop := spec.Loop
	idleWindow := idleWindowOf(loop)
	readStatus := loop.ReadStatus
	if readStatus == nil {
		readStatus = readStatusAt
	}
	run.before, run.lastKnown = first, first.CurrentProducer
	restepped := false
	traceID := ""
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		logger.Error("shed: loop panicked while stepping", "loop_id", loopID, "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
		killStepTree(*pid)
		cause := fmt.Sprintf("loop-panicked: %v", recovered)
		if pid.hasChild() && pid.TraceID != "" && loop.OnStepOrphaned != nil {
			if note := loop.OnStepOrphaned(pid.TraceID); note != "" {
				cause += "; " + note
			}
		}
		run.res = childResult{traceID: traceID, cause: cause}
		run.stop = LoopStopInterrupted
	}()

	for {
		traceID = logger.NewTraceID()
		current, present, readErr := readStatus(spec.StatusPath, spec.StatusLockPath)
		if present {
			run.before = current
			run.lastKnown = current.CurrentProducer
			childTraceID := traceID
			run.res = runChild(ctx, spec, argv, traceID, idleWindow, func(child proc.TreeRecord) {
				pid.Child, pid.TraceID, pid.CurrentProducer, pid.HistoryLength = child, childTraceID, current.CurrentProducer, len(current.History)
				if err := WriteLoopPIDRecord(loop.PIDPath, *pid); err != nil {
					logger.Warn("shed: loop could not update its pid file", "loop_id", loopID, "error", err.Error())
				}
			})
			obj.Steps++
		} else {
			if readErr != nil && !errors.Is(readErr, state.ErrDecode) && !restepped {
				restepped = true
				cause := "status-unreadable: " + readErr.Error()
				obj.Restep = &loopRestep{Producer: run.lastKnown, Error: cause}
				logger.Warn("shed: loop re-reads an unreadable status file", "status", spec.StatusPath, "error", readErr.Error())
				continue
			}
			cause := "status-missing"
			if readErr != nil {
				cause = "status-unreadable: " + readErr.Error()
			}
			logger.Warn("shed: loop stops on its status file", "status", spec.StatusPath, "cause", cause)
			run.res = childResult{traceID: traceID, cause: cause, statusStop: true, statusErr: readErr}
		}

		res := run.res
		kind, _ := res.full["kind"].(string)
		transient, _ := res.full["transient"].(string)
		keepGoing, _ := res.full["continue"].(bool)
		stateName, _ := res.full["state"].(string)
		reason, _ := res.full["reason"].(string)
		facts := childFacts{
			success:        res.ok(),
			keepGoing:      keepGoing,
			conditionPause: stateName == string(shedengine.StatePaused) && isConditionReason(reason),
			answered:       res.full != nil,
			kind:           kind,
			transient:      shedengine.TransientClass(transient),
			restepped:      restepped,
		}
		if facts.success {
			restepped = false
			if next, _ := res.full["next"].(string); next != "" {
				run.lastKnown = next
			}
		}
		stop := decideChildStop(facts)
		if stop == childCheckClass {
			facts.classChecked = true
			facts.leftToDriver = loop.LeavesToDriver != nil && loop.LeavesToDriver(facts.transient)
			stop = decideChildStop(facts)
		}
		switch stop {
		case childContinue:
			continue
		case childRestep:
			restepped = true
			errText, _ := res.full["error"].(string)
			obj.Restep = &loopRestep{Producer: run.before.CurrentProducer, Error: errText, Transient: transient}
			logger.Warn("shed: loop re-steps a transient failure", "producer", run.before.CurrentProducer, "transient", transient, "error", errText)
			continue
		case childHalted:
			run.stop, run.stopReason = LoopStopHalted, reason
		case childCondition:
			run.stop, run.stopReason = LoopStopCondition, reason
		case childBusy:
			run.stop = LoopStopBusy
		case childError:
			run.stop = LoopStopError
		case childInterrupted:
			run.stop = LoopStopInterrupted
		}
		return run
	}
}

// recordTerminatingSignals watches for a terminating signal until the function it returns first is called.
// A signal that arrives is written to the loop log as a mark of loopID, and then ends the process through LoopSpec.Raise.
// The mark names the lym process LoopSpec.EndedBy reports as the sender, or says the sender was outside lym's ends.
// Such a signal comes from whatever ends the run's processes, as a cancel, a teardown or a reap does, and it reaches the step child too, so the loop writes no envelope and leaves the stop to the waiter's dead-loop stop, which reads the mark.
// The second function reports whether a signal has arrived; once one has, it waits for Raise to return before it answers true, so the caller leaves the ending of the process to Raise.
// The step child can be seen dead before the loop's own signal is delivered.
// LoopSpec.EndedBy can report an end before the signal is delivered.
// The second function then first waits a few seconds for the signal.
func recordTerminatingSignals(loop LoopSpec, loopID string) (stop func(), signalled func() bool) {
	signals := loop.Signals
	if signals == nil {
		signals = notifyTerminatingSignals
	}
	raise := loop.Raise
	if raise == nil {
		raise = raiseSignal
	}
	received, stopNotify := signals()
	done := make(chan struct{})
	var arrived atomic.Bool
	raised := make(chan struct{})
	go func() {
		select {
		case sig := <-received:
			arrived.Store(true)
			sender := signalSenderClause(loop)
			logger.Warn("shed: loop received a terminating signal and ends without an envelope", "loop_id", loopID, "signal", sig.String(), "sender", sender)
			appendLoopLogMark(loop.LogPath, loopLogMark(loopID, "received signal "+sig.String()+sender+" and ends without an envelope"))
			raise(sig)
			close(raised)
		case <-done:
		}
	}()
	stop = func() {
		close(done)
		stopNotify()
	}
	signalled = func() bool {
		if !arrived.Load() {
			if loop.EndedBy == nil {
				return false
			}
			if _, ended := loop.EndedBy(); !ended {
				return false
			}
			select {
			case <-raised:
			case <-time.After(signalDeliveryBound):
				if !arrived.Load() {
					return false
				}
			}
		}
		<-raised
		return true
	}
	return stop, signalled
}

// signalDeliveryBound is how long the loop waits for the signal of an end that named it.
// It stays under the time an end gives a process before it kills it.
const signalDeliveryBound = 4 * time.Second

// signalSenderClause returns the clause of a signal mark that names the signal's sender:
// the lym process loop.EndedBy reports, or a sender outside lym's ends when it reports none.
// The clause of an end the run's next driver resumes says so.
func signalSenderClause(loop LoopSpec) string {
	if loop.EndedBy != nil {
		if ender, ok := loop.EndedBy(); ok {
			if ender.Resumes {
				return resumedByLymMarkText + ender.By
			}
			return endedByLymMarkText + ender.By
		}
	}
	return outsideLymMarkText
}

// notifyTerminatingSignals is the production Signals: SIGINT, SIGTERM and SIGHUP through os/signal.
func notifyTerminatingSignals() (<-chan os.Signal, func()) {
	received := make(chan os.Signal, 1)
	signal.Notify(received, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	return received, func() { signal.Stop(received) }
}

// raiseGrace is how long raiseSignal waits for the process to end by the signal it sent itself.
const raiseGrace = time.Second

// raiseSignal is the production Raise: it restores sig's default action and sends sig to this process again, so the process ends by the signal its sender sent.
// A process that outlives the grace, as one whose signal was inherited as ignored does, exits with status 128 plus the signal's number, and with status 1 where the platform cannot send sig to a process.
func raiseSignal(sig os.Signal) {
	signal.Reset(sig)
	status := 1
	if self, err := os.FindProcess(os.Getpid()); err == nil && self.Signal(sig) == nil {
		time.Sleep(raiseGrace)
		if number, ok := sig.(syscall.Signal); ok {
			status = 128 + int(number)
		}
	}
	os.Exit(status)
}

// endWithoutEnvelope logs reason, why loop loopID ends before its first step without an envelope.
// It also marks the reason in the loop log, where a waiter's stop reads it.
// It returns the loop's exit code, 1.
func endWithoutEnvelope(loop LoopSpec, loopID, reason string) int {
	logger.Warn("shed: loop ends without an envelope", "loop_id", loopID, "reason", reason)
	appendLoopLogMark(loop.LogPath, loopLogMark(loopID, "ends without an envelope: "+reason))
	return 1
}

// loopStartRefusal names the reason a loop that holds the loop lock must not step, or the empty string when it may.
// The teardown's mark bars every loop, a pid file with no envelope is a dead loop's record the next waiter reports, and an undelivered envelope is a finished loop's result a waiter has not printed.
func loopStartRefusal(loop LoopSpec) string {
	record, hasRecord, err := ReadLoopPIDRecord(loop.PIDPath)
	if err != nil {
		return err.Error()
	}
	_, hasEnvelope := readLoopEnvelopeFile(loop.EnvelopePath)
	switch {
	case hasRecord && record.LoopID == TeardownLoopID:
		return "the pair's session end put the teardown mark in the pid file"
	case hasRecord && !hasEnvelope:
		return "the pid file records a loop that ended without an envelope"
	case hasEnvelope:
		return "an undelivered envelope waits for its waiter"
	}
	return ""
}

// runChild runs one child step under a fresh trace id and reads back what it left.
// The child's own record, <StepsDir>/<traceID>.json, is its full envelope;
// a child that refused before its step body ran left an error envelope on stdout instead;
// a child that left neither is reported interrupted for the cause its exit gives, followed by its command line and an excerpt of its captured stderr, or for the cause the watchdog's kill renders when the idle watch killed it, which ends with the note OnWatchdogKill returned.
// The exit cause ends with the note OnStepOrphaned returned for the child's trace id, when it returned one.
// record is told the child's process tree when it starts and the zero record when it has exited.
// idleWindow is the window of the child's idle watch, and zero disarms it.
func runChild(ctx context.Context, spec *Spec, argv []string, traceID string, idleWindow time.Duration, record func(proc.TreeRecord)) childResult {
	loop := spec.Loop
	var stdout bytes.Buffer
	stderrPath := ""
	if loop.StopFiles != nil {
		_, stderrPath = loop.StopFiles(traceID)
	}
	runner := loop.Runner
	if runner == nil {
		runner = procChildRunner
	}
	child, tries, err := startChild(ctx, loop, runner, ChildRequest{
		Argv:       append([]string{loop.Executable}, argv...),
		Env:        childEnvironment(traceID),
		Stdout:     &stdout,
		StderrPath: stderrPath,
	}, traceID)
	if err != nil {
		logger.Warn("shed: loop child did not start", "trace_id", traceID, "error", err.Error())
		cause := fmt.Sprintf("start-failed after %d tries: %s", tries, err.Error())
		if proc.IsSpawnBusy(err) {
			cause += "; the executable was open for writing, as while a deploy replaces it in place"
		}
		return childResult{traceID: traceID, cause: cause}
	}
	record(child.Record())
	now := loop.Now
	if now == nil {
		now = time.Now
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- child.Wait() }()
	kill, waitErr := waitForChild(ctx, loop, child, now(), traceID, idleWindow, waitDone)
	logger.Info("shed: loop child exited", "pid", child.Record().PID, "trace_id", traceID, "idle_kill", kill != nil, "error", errorText(waitErr))
	// A child ended by a terminating signal never finished its step, and what signalled it may be ending the loop too.
	// The pid record keeps naming it, so the stop of a loop that dies here still reports the step in flight.
	if kill != nil || !endedByTerminatingSignal(waitErr) {
		record(proc.TreeRecord{})
	}
	killNote := ""
	if kill != nil && loop.OnWatchdogKill != nil {
		killNote = loop.OnWatchdogKill(*kill)
	}
	appendLoopChildOutput(loop.LogPath, traceID, stdout.Bytes())

	if spec.StepsDir != "" {
		path := filepath.Join(spec.StepsDir, traceID+envelopeSuffix)
		if data, err := os.ReadFile(path); err == nil {
			var full map[string]any
			if json.Unmarshal(data, &full) == nil {
				return childResult{traceID: traceID, full: full, path: path}
			}
		}
	}
	if full, ok := stdoutErrEnvelope(stdout.Bytes()); ok {
		return childResult{traceID: traceID, full: full}
	}
	if kill != nil {
		return childResult{traceID: traceID, cause: kill.cause(killNote), note: "watchdog: the step showed no trace write or agent activity for " + kill.Idle.Round(time.Second).String() + " and was killed"}
	}
	cause := "exited"
	if waitErr != nil {
		cause += ": " + waitErr.Error()
	}
	cause += "; command: " + strings.Join(append([]string{loop.Executable}, argv...), " ")
	if excerpt := stderrExcerpt(stderrPath); excerpt != "" {
		cause += "; stderr: " + excerpt
	}
	if loop.OnStepOrphaned != nil {
		if note := loop.OnStepOrphaned(traceID); note != "" {
			cause += "; " + note
		}
	}
	return childResult{traceID: traceID, cause: cause}
}

// endedByTerminatingSignal reports whether waitErr says a process was ended by SIGINT, SIGTERM or SIGHUP.
func endedByTerminatingSignal(waitErr error) bool {
	var exit *exec.ExitError
	if !errors.As(waitErr, &exit) {
		return false
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		return false
	}
	signalled := status.Signal()
	return signalled == syscall.SIGINT || signalled == syscall.SIGTERM || signalled == syscall.SIGHUP
}

// childEnvironment is the process environment with LYM_TRACE_ID set to traceID, so the child keeps its own trace group.
func childEnvironment(traceID string) []string {
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, logger.TraceIDEnv+"=") {
			env = append(env, entry)
		}
	}
	return append(env, logger.TraceIDEnv+"="+traceID)
}

// readStatusFile reads the status file, reporting false when it is missing or unreadable.
func readStatusFile(spec *Spec) (shedengine.Status, bool) {
	st, found, _ := readStatusAt(spec.StatusPath, spec.StatusLockPath)
	return st, found
}

// readStatusAt reads the status file at statusPath.
// found is false when the file is missing, with a nil error, or unreadable, with the read error.
func readStatusAt(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
	st, found, err := state.ReadJSON[shedengine.Status](statusPath, statusLockPath)
	if err != nil || !found {
		return shedengine.Status{}, false, err
	}
	return st, true, nil
}

// statusStopWayForward returns the trailing `way forward:` clause of a stop on an absent or unreadable status file.
// A nil readErr is an absent file, which the recipe's own reseed answers; a decode error and any other read error each get their own clause.
func statusStopWayForward(spec *Spec, readErr error) string {
	switch {
	case readErr == nil:
		return shedengine.MissingStatusClause(spec.MissingStatusWayForward)
	case errors.Is(readErr, state.ErrDecode):
		return fmt.Sprintf("way forward: re-run lym shed step %s --until-stop with a lym binary that decodes the status file, as after a version skew where an older loop binary cannot decode a file a newer one wrote; otherwise report the stop to the run's parent with the status file and the loop log", spec.RunID)
	default:
		return fmt.Sprintf("way forward: re-run lym shed step %s --until-stop", spec.RunID)
	}
}

// unrecordedStopError returns the error of a failed stop that could not be written into the status file.
// That file then records no stop and may still read running with no loop behind it.
// The error names writeErr and the status file, then stopText, the error the status file would have recorded.
// It ends with a way forward that names the loop log and sends the stop to the run's parent before any re-run.
func unrecordedStopError(spec *Spec, stopText string, writeErr error) string {
	return fmt.Sprintf("shedverbs: could not record the failed stop of run %s, so status file %s does not record it: %v; unrecorded stop: %s; way forward: report the stop to the run's parent with the status file and the loop log %s before any re-run of lym shed step %s --until-stop",
		spec.RunID, spec.StatusPath, writeErr, stopText, spec.Loop.LogPath, spec.RunID)
}

// traceFilesOf lists the trace files of the child under traceID, or none when the arming module told no lister or it failed.
func traceFilesOf(loop LoopSpec, traceID string) []string {
	if loop.TraceFiles == nil {
		return nil
	}
	files, err := loop.TraceFiles(traceID)
	if err != nil {
		logger.Warn("shed: loop could not list a child's trace files", "trace_id", traceID, "error", err.Error())
		return nil
	}
	return files
}

// interruptedTraceFile returns the first trace file of the child under traceID, or its captured stderr when it left no trace file and the capture is not empty, or "" when it left neither.
// A child that died before its logger wrote leaves no trace, and its stderr then holds what it said.
func interruptedTraceFile(loop LoopSpec, traceID string) string {
	if files := traceFilesOf(loop, traceID); len(files) > 0 {
		return files[0]
	}
	if loop.StopFiles == nil {
		return ""
	}
	_, stderrPath := loop.StopFiles(traceID)
	if info, err := os.Stat(stderrPath); err != nil || info.Size() == 0 {
		return ""
	}
	return stderrPath
}

// stderrExcerptLines caps the lines of a child's stderr an interrupted cause carries.
const stderrExcerptLines = 3

// goCrashPrefixes open the line a Go program writes to stderr when it panics or dies of a runtime fatal error, which exits with status 2.
var goCrashPrefixes = []string{"panic: ", "fatal error: ", "runtime: "}

// stderrExcerpt returns the excerpt of the stderr file at path, or "" when it is empty or unreadable.
func stderrExcerpt(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return outputExcerpt(strings.Split(string(data), "\n"))
}

// outputExcerpt returns at most stderrExcerptLines of the non-empty lines of a process's output, joined with " | ", or "" when there are none.
// A Go crash's lines are taken from its first crash line on, since the goroutine stacks that follow it name no cause;
// otherwise the last lines are taken.
func outputExcerpt(output []string) string {
	var lines []string
	for _, line := range output {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	excerpt := lines[max(len(lines)-stderrExcerptLines, 0):]
	for i, line := range lines {
		if slices.ContainsFunc(goCrashPrefixes, func(prefix string) bool { return strings.HasPrefix(line, prefix) }) {
			excerpt = lines[i:min(i+stderrExcerptLines, len(lines))]
			break
		}
	}
	return strings.Join(excerpt, " | ")
}

// copyTraceFiles concatenates files, in order, into dest, and reports whether a copy was written.
func copyTraceFiles(files []string, dest string) bool {
	if dest == "" || len(files) == 0 {
		return false
	}
	var joined bytes.Buffer
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			logger.Warn("shed: loop could not read a trace file to copy", "path", file, "error", err.Error())
			continue
		}
		joined.Write(data)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		logger.Warn("shed: loop could not create the trace copy directory", "path", dest, "error", err.Error())
		return false
	}
	if err := os.WriteFile(dest, joined.Bytes(), 0o644); err != nil {
		logger.Warn("shed: loop could not write the trace copy", "path", dest, "error", err.Error())
		return false
	}
	return true
}

// appendLoopLog appends data to the loop log at path; an empty path or empty data keeps nothing.
func appendLoopLog(path string, data []byte) {
	if path == "" || len(data) == 0 {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		logger.Warn("shed: loop could not create the loop log directory", "path", path, "error", err.Error())
		return
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		logger.Warn("shed: loop could not open the loop log", "path", path, "error", err.Error())
		return
	}
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		logger.Warn("shed: loop could not write the loop log", "path", path, "error", err.Error())
	}
}

// loopChildOutputPrefix opens every loop log line that holds a finished child's standard output.
// That output is mostly the child's envelope.
// It tells a child's output from the loop's own output, the lines a dead-loop stop excerpts.
const loopChildOutputPrefix = "lym shed: step "

// appendLoopChildOutput appends the standard output of the child under traceID to the loop log at path.
// Each line opens with loopChildOutputPrefix and the trace id, and the first opens a line of its own.
// Empty output keeps nothing.
func appendLoopChildOutput(path, traceID string, stdout []byte) {
	text := strings.TrimSuffix(string(stdout), "\n")
	if text == "" {
		return
	}
	var lines strings.Builder
	lines.WriteString(newlineIfUnterminated(path))
	for _, line := range strings.Split(text, "\n") {
		lines.WriteString(loopChildOutputPrefix + traceID + " output: " + line + "\n")
	}
	appendLoopLog(path, []byte(lines.String()))
}

// appendLoopLogMark appends mark to the loop log at path on a line of its own, even when the log's last line of output has no newline.
func appendLoopLogMark(path, mark string) {
	appendLoopLog(path, []byte(newlineIfUnterminated(path)+mark))
}

// newlineIfUnterminated returns "\n" when the file at path is non-empty and does not end in a newline, and "" otherwise, including when it cannot be read.
func newlineIfUnterminated(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() == 0 {
		return ""
	}
	last := make([]byte, 1)
	if _, err := file.ReadAt(last, info.Size()-1); err != nil || last[0] == '\n' {
		return ""
	}
	return "\n"
}

// errorText is err's text, or the empty string for a nil error.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
