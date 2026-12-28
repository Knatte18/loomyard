//go:build !windows

// loop_unix_integration_test.go holds the loop and keeper tests
// that rely on real Unix processes, process groups and signals.

package shedverbs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLoopIntegration_ProcessTree(t *testing.T) {
	tiergate.Require(t, 1)
	tests := []struct {
		name     string
		parallel bool
		run      func(t *testing.T)
	}{
		{"a child tree dies with its loop", false, assertChildTreeDiesWithLoop},
		{"a panic kills the in-flight step tree", false, assertPanicKillsTheInFlightStepTree},
		{"a signalled child stays recorded in flight", true, assertSignalledChildStaysRecorded},
		{"the keeper waits through a terminating signal", true, assertKeeperWaitsThroughASignal},
		{"the process exits are marked in the loop log", true, assertProcessExitsAreMarked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.parallel {
				t.Parallel()
			}
			tt.run(t)
		})
	}
}

// assertChildTreeDiesWithLoop signals a loop whose step never ends, from outside lym and through a lym end.
func assertChildTreeDiesWithLoop(t *testing.T) {
	t.Run("a signal from outside lym stops the run as loop-exited", func(t *testing.T) {
		dir, record := killWaiterOfStuckLoop(t)
		if err := syscall.Kill(record.Loop.PID, syscall.SIGTERM); err != nil {
			t.Fatalf("terminate the loop: %v", err)
		}

		loopObj := assertDeadLoopOfSignal(t, dir, record, "loop-exited")

		detail, _ := loopObj["detail"].(string)
		wantMark := strings.TrimSuffix(loopLogMark(record.LoopID, "received signal terminated"+outsideLymMarkText+" and ends without an envelope"), "\n")
		if !strings.Contains(detail, "; loop exit: "+wantMark+" | ") || !strings.Contains(detail, "; its step tree was still running and was killed") {
			t.Errorf("second waiter loop.detail = %q; want the outside signal mark %q and the killed step tree", detail, wantMark)
		}
	})
	t.Run("a lym end stops the run as deliberate, naming the ending process", func(t *testing.T) {
		dir, record := killWaiterOfStuckLoop(t)
		if _, err := runproc.End(filepath.Join(dir, helperProcsDir), "run-1", os.Getpid()); err != nil {
			t.Fatalf("end the run's processes: %v", err)
		}

		loopObj := assertDeadLoopOfSignal(t, dir, record, "loop-ended-by-lym")

		detail, _ := loopObj["detail"].(string)
		wantSender := fmt.Sprintf("received signal terminated from lym's end of the run's processes by process %d (", os.Getpid())
		if loopObj["deliberate_stop"] != true || !strings.Contains(detail, wantSender) {
			t.Errorf("second waiter loop deliberate_stop/detail = %v/%q; want true, naming %q", loopObj["deliberate_stop"], detail, wantSender)
		}
	})
}

// killWaiterOfStuckLoop starts a waiter whose loop runs a step that never ends and kills the waiter.
// It checks that the loop and its step tree outlive it.
// It returns the helper directory and the loop's pid record.
func killWaiterOfStuckLoop(t *testing.T) (string, LoopPIDRecord) {
	t.Helper()
	dir := t.TempDir()
	spec := helperSpec(dir, "")
	status := shedengine.Status{CurrentProducer: "A", State: shedengine.StateRunning, History: []shedengine.HistoryEntry{}}
	if err := state.WriteJSON(spec.StatusPath, spec.StatusLockPath, status); err != nil {
		t.Fatalf("write the status file: %v", err)
	}

	// stuckStepEvidence renders what the step's processes wrote and the status file.
	stuckStepEvidence := func() string {
		stderr, _ := os.ReadFile(filepath.Join(dir, helperWaiterStderr))
		log, _ := os.ReadFile(spec.Loop.LogPath)
		file, err := os.ReadFile(spec.StatusPath)
		return fmt.Sprintf("stderr:\n%s\nloop log:\n%s\nstatus file (read error %v):\n%s", stderr, log, err, file)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(stuckStepEvidence())
		}
	})

	waiter, _ := startHelperWaiter(t, dir)
	t.Cleanup(func() { _ = waiter.Process.Kill() })
	var record LoopPIDRecord
	var grandchild int
	// A wait that times out below fails before the pids are all known, so this kills what the record names by then.
	t.Cleanup(func() {
		if left, found, err := ReadLoopPIDRecord(spec.Loop.PIDPath); err == nil && found && left.Child.PID != 0 {
			_, _ = proc.KillTree(left.Child)
			_ = proc.KillPID(left.Loop.PID)
		}
	})
	pollkit.WaitFor(t, loopStepBound, loopPollInterval, "the loop's step child to start a grandchild", func() bool {
		found := false
		var err error
		record, found, err = ReadLoopPIDRecord(spec.Loop.PIDPath)
		data, readErr := os.ReadFile(filepath.Join(dir, "grandchild.pid"))
		if err != nil || !found || record.Child.PID == 0 || readErr != nil {
			return false
		}
		grandchild, err = strconv.Atoi(string(data))
		return err == nil
	})
	t.Cleanup(func() {
		_, _ = proc.KillTree(record.Child)
		_ = proc.KillPID(record.Loop.PID)
		_ = proc.KillPID(grandchild)
	})
	childTraceID, err := os.ReadFile(filepath.Join(dir, "trace.id"))
	if err != nil || record.TraceID == "" || record.TraceID != string(childTraceID) {
		t.Errorf("pid record trace id = %q; want the trace id the child ran under, %q (read error %v)", record.TraceID, childTraceID, err)
	}

	if err := waiter.Process.Kill(); err != nil {
		t.Fatalf("kill the waiter: %v", err)
	}
	_ = waiter.Wait()
	if loopLockFree(spec.Loop.LockPath) || processEnded(record.Loop.PID) || processEnded(record.Child.PID) || processEnded(grandchild) {
		t.Fatalf("after the waiter's death the loop, its child or the grandchild ended; want all three to outlive the waiter")
	}
	return dir, record
}

// assertDeadLoopOfSignal waits for the signalled loop of dir to be gone and runs a second waiter over it.
// It checks that the waiter stops the run failed with cause, names the in-flight step and leaves no step tree.
// It returns the stop's loop object.
func assertDeadLoopOfSignal(t *testing.T, dir string, record LoopPIDRecord, cause string) map[string]any {
	t.Helper()
	spec := helperSpec(dir, "")
	grandchildData, err := os.ReadFile(filepath.Join(dir, "grandchild.pid"))
	if err != nil {
		t.Fatalf("read the grandchild's pid: %v", err)
	}
	grandchild, err := strconv.Atoi(string(grandchildData))
	if err != nil {
		t.Fatalf("decode the grandchild's pid %q: %v", grandchildData, err)
	}
	pollkit.WaitFor(t, loopExitTimeout, loopPollInterval, "the step child to die with the loop", func() bool { return processEnded(record.Child.PID) })
	// The waiter that spawned the keeper is dead, so only the keeper can record the loop's exit status.
	exitMark := strings.TrimSuffix(loopLogMark(record.LoopID, fmt.Sprintf("process %d exited: signal: terminated", record.Loop.PID)), "\n")
	pollkit.WaitFor(t, loopExitTimeout, loopPollInterval, "the keeper to mark the loop's exit status", func() bool {
		log, err := os.ReadFile(spec.Loop.LogPath)
		return err == nil && strings.Contains(string(log), exitMark)
	})

	second, out := startHelperWaiter(t, dir)
	secondExit := make(chan error, 1)
	go func() { secondExit <- second.Wait() }()
	select {
	case err := <-secondExit:
		if err == nil {
			t.Errorf("the second waiter exited 0; want the interrupted stop's exit 1")
		}
	case <-time.After(loopStepBound):
		_ = second.Process.Kill()
		<-secondExit
		t.Fatalf("the second waiter did not exit within %s", loopStepBound)
	}
	var env map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &env); err != nil {
		t.Fatalf("decode the second waiter's envelope from %q: %v", out.String(), err)
	}
	if errText, _ := env["error"].(string); env["kind"] != KindInterrupted || !strings.Contains(errText, "("+cause+")") {
		t.Errorf("second waiter kind/error = %v/%v; want the %s stop", env["kind"], env["error"], cause)
	}
	loopObj, _ := env["loop"].(map[string]any)
	detail, _ := loopObj["detail"].(string)
	if !strings.Contains(detail, "; step A was in flight under trace "+record.TraceID) || !strings.Contains(detail, " | "+exitMark) {
		t.Errorf("second waiter loop.detail = %q; want the in-flight step with its trace and the loop's exit mark", detail)
	}
	pollkit.WaitFor(t, loopExitTimeout, loopPollInterval, "the dead loop's step tree to be killed", func() bool { return processEnded(grandchild) })
	if st, found, err := state.ReadJSON[shedengine.Status](spec.StatusPath, spec.StatusLockPath); err != nil || !found || st.State != shedengine.StateFailed {
		t.Errorf("status = %+v, %v, %v; want failed", st, found, err)
	}
	return loopObj
}

// groupChild is a Child whose record names a real process group.
type groupChild struct{ record proc.TreeRecord }

func (c groupChild) Wait() error             { return nil }
func (c groupChild) Quit() error             { return nil }
func (c groupChild) Kill() error             { return nil }
func (c groupChild) Record() proc.TreeRecord { return c.record }

// assertPanicKillsTheInFlightStepTree checks that a loop that panics with a step child in flight
// stops as interrupted and kills the child's process tree.
func assertPanicKillsTheInFlightStepTree(t *testing.T) {
	sleeper := execkit.Command("sleep", "60")
	sleeper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleeper.Start(); err != nil {
		t.Fatalf("start the stand-in step child: %v", err)
	}
	reaped := make(chan struct{})
	go func() {
		_ = sleeper.Wait()
		close(reaped)
	}()
	t.Cleanup(func() {
		_ = sleeper.Process.Kill()
		<-reaped
	})
	pid := sleeper.Process.Pid
	startTime, _ := proc.StartTime(pid)
	fx := newLoopFixture(t)
	fx.spec.Loop.Runner = func(context.Context, ChildRequest) (Child, error) {
		return groupChild{record: proc.TreeRecord{PID: pid, PGID: pid, StartTime: startTime}}, nil
	}
	// The loop reads its clock right after it records the child, so the read panics with the child in flight.
	fx.spec.Loop.Now = func() time.Time { panic("boom") }

	env, _ := fx.execute()

	if env["kind"] != KindInterrupted {
		t.Errorf("envelope kind = %v; want the interrupted loop-panicked stop", env["kind"])
	}
	pollkit.WaitFor(t, loopExitTimeout, loopPollInterval, "the panicked loop's in-flight step tree to be killed", func() bool { return processEnded(pid) })
}

// assertSignalledChildStaysRecorded checks that a step child ended by a terminating signal stays recorded,
// and that one that exited on its own is cleared.
// A lym end signals the loop and its step child together,
// and the child can be reaped first.
func assertSignalledChildStaysRecorded(t *testing.T) {
	tests := []struct {
		name         string
		script       string
		wantRecorded bool
	}{
		{"a child ended by a terminating signal stays recorded", "kill -TERM $$", true},
		{"a child that exited on its own is cleared", "exit 1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			waitErr := execkit.Command("sh", "-c", tt.script).Run()
			if waitErr == nil {
				t.Fatalf("sh -c %q succeeded; want a failed exit", tt.script)
			}
			fx := newLoopFixture(t, func(*loopFixture, string, ChildRequest) error { return waitErr })
			observed, recorded := false, false
			// The loop asks for the orphaned step's note right after the child's exit, before it removes its pid file.
			fx.spec.Loop.OnStepOrphaned = func(string) string {
				record, found, err := ReadLoopPIDRecord(fx.spec.Loop.PIDPath)
				observed, recorded = found && err == nil, record.Child.PID != 0
				return ""
			}

			fx.execute()

			if !observed || recorded != tt.wantRecorded {
				t.Errorf("pid record after sh -c %q: read %v, child recorded %v; want read and recorded %v", tt.script, observed, recorded, tt.wantRecorded)
			}
		})
	}
}

// openLoopLog creates the loop log of spec holding the starting mark a spawn writes.
// It returns the log open for appending as a keeper's output.
func openLoopLog(t *testing.T, spec *Spec) *os.File {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(spec.Loop.LogPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec.Loop.LogPath, []byte(loopLogMark("loop-x", loopStartingMark)), 0o644); err != nil {
		t.Fatal(err)
	}
	log, err := os.OpenFile(spec.Loop.LogPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	return log
}

// assertKeeperWaitsThroughASignal checks that a keeper that receives a terminating signal
// keeps waiting for its loop process,
// and then returns 1 and marks the process's exit status 3 in the loop log.
func assertKeeperWaitsThroughASignal(t *testing.T) {
	spec := helperSpec(t.TempDir(), "/bin/sh")
	log := openLoopLog(t, spec)
	gate := filepath.Join(t.TempDir(), "gate")
	openGate := func() { _ = os.WriteFile(gate, nil, 0o644) }
	t.Cleanup(openGate)
	// The channel is unbuffered, so a send completes only when the keeper's own goroutine receives the signal.
	received := make(chan os.Signal)
	spec.Loop.Signals = func() (<-chan os.Signal, func()) { return received, func() {} }
	codes := make(chan int, 1)
	go func() {
		script := "while [ ! -e " + gate + " ]; do sleep 0.05; done; exit 3"
		codes <- keepLoop(spec, "loop-x", []string{"-c", script}, log)
	}()

	select {
	case received <- syscall.SIGTERM:
	case <-time.After(30 * time.Second):
		t.Fatal("the keeper did not receive the terminating signal")
	}
	select {
	case code := <-codes:
		t.Fatalf("keepLoop returned %d after the signal while the loop process still ran; want it to keep waiting", code)
	default:
	}
	openGate()
	select {
	case code := <-codes:
		if code != 1 {
			t.Errorf("keepLoop = %d; want 1 for the loop process's exit status 3", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("keepLoop did not return after the loop process ended")
	}

	want := regexp.MustCompile(`^; loop exit: lym shed: loop loop-x process [0-9]+ exited: exit status 3$`)
	if got := loopExitEvidence(spec.Loop, "loop-x", ""); !want.MatchString(got) {
		t.Errorf("loopExitEvidence = %q; want it to match %s", got, want)
	}
}

// assertProcessExitsAreMarked checks that the loop log marks how a keeper or a loop process exited,
// and marks a loop process that did not start.
// Where a keeper runs a loop process, it also checks the keeper's return value and the number of OnStart runs.
func assertProcessExitsAreMarked(t *testing.T) {
	// spawnAndReap runs script as a keeper the waiter's spawn starts and reaps.
	spawnAndReap := func(t *testing.T, spec *Spec, script string, wantCode, wantStarts int) {
		exited, err := spawnLoop(context.Background(), spec, "loop-x", []string{"-c", script})
		if err != nil {
			t.Fatalf("spawnLoop = %v; want the process started", err)
		}
		<-exited
	}
	// keep runs script as the loop process a keeper starts, after the starting mark a spawn would write.
	keep := func(t *testing.T, spec *Spec, script string, wantCode, wantStarts int) {
		log := openLoopLog(t, spec)
		spec.Loop.Signals = func() (<-chan os.Signal, func()) { return nil, func() {} }
		starts := 0
		spec.Loop.OnStart = func() { starts++ }
		if code := keepLoop(spec, "loop-x", []string{"-c", script}, log); code != wantCode {
			t.Errorf("keepLoop = %d; want %d", code, wantCode)
		}
		if starts != wantStarts {
			t.Errorf("OnStart ran %d times; want %d", starts, wantStarts)
		}
	}
	tests := []struct {
		name string
		// executable, when set, replaces the program the spec runs.
		executable string
		// script is the shell script the marked process runs.
		script string
		run    func(t *testing.T, spec *Spec, script string, wantCode, wantStarts int)
		// wantCode and wantStarts are the keeper's return value and the number of OnStart runs;
		// the waiter's spawn has neither.
		wantCode, wantStarts int
		want                 *regexp.Regexp
	}{
		{
			// The output ends without a newline, so the exit mark must open its own line to stay a mark.
			name:   "the waiter's spawn marks its keeper's exit status",
			script: "printf crashed >&2; exit 3",
			run:    spawnAndReap,
			want:   regexp.MustCompile(`^; loop exit: lym shed: loop loop-x keeper process [0-9]+ exited: exit status 3; loop log: crashed$`),
		},
		{
			name:       "the keeper marks the loop process's exit status",
			script:     "printf crashed >&2; exit 3",
			run:        keep,
			wantCode:   1,
			wantStarts: 1,
			want:       regexp.MustCompile(`^; loop exit: lym shed: loop loop-x process [0-9]+ exited: exit status 3; loop log: crashed$`),
		},
		{
			name:       "the keeper marks a loop process that exited cleanly",
			script:     "exit 0",
			run:        keep,
			wantCode:   0,
			wantStarts: 1,
			want:       regexp.MustCompile(`^; loop exit: lym shed: loop loop-x process [0-9]+ exited: exit status 0$`),
		},
		{
			name:       "the keeper marks the signal that killed the loop process",
			script:     "kill -9 $$",
			run:        keep,
			wantCode:   1,
			wantStarts: 1,
			want:       regexp.MustCompile(`^; loop exit: lym shed: loop loop-x process [0-9]+ exited: signal: killed$`),
		},
		{
			name:       "the keeper marks a loop process that did not start and runs no OnStart",
			executable: "/nonexistent/loop-executable",
			run:        keep,
			wantCode:   1,
			wantStarts: 0,
			want:       regexp.MustCompile(`^; loop exit: lym shed: loop loop-x could not start: fork/exec /nonexistent/loop-executable: .+$`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			spec := helperSpec(t.TempDir(), "/bin/sh")
			if tt.executable != "" {
				spec.Loop.Executable = tt.executable
			}

			tt.run(t, spec, tt.script, tt.wantCode, tt.wantStarts)

			if got := loopExitEvidence(spec.Loop, "loop-x", ""); !tt.want.MatchString(got) {
				t.Errorf("loopExitEvidence = %q; want it to match %s", got, tt.want)
			}
		})
	}
}
