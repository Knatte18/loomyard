// loop_test.go drives step's --until-stop loop through stepCmd over a fake ChildRunner that writes step records, stdout envelopes and status files the way a child would,
// and a fake trace lister over files in the test's directory.
// No test in this file calls t.Parallel: the loop logs through the process-global logger.

package shedverbs

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// loopFixture is one loop run's fake world: a seeded status file, a steps directory and a Runner that plays the scripted children in order.
type loopFixture struct {
	t        *testing.T
	paths    testPaths
	stepsDir string
	spec     *Spec
	scripts  []childScript
	// mu guards requests, which a detached loop running beside its waiter appends to.
	mu       sync.Mutex
	requests []ChildRequest
	// traces maps a child's trace id to the trace files the fake lister reports for it.
	traces map[string][]string
}

// childScript plays one child: it writes what the child would leave behind and returns what Wait reports.
type childScript func(fx *loopFixture, traceID string, req ChildRequest) error

// fakeChild is the Child a scripted run returns; the script has already run when it is built.
type fakeChild struct{ waitErr error }

func (c fakeChild) Wait() error             { return c.waitErr }
func (c fakeChild) Quit() error             { return nil }
func (c fakeChild) Kill() error             { return nil }
func (c fakeChild) Record() proc.TreeRecord { return proc.TreeRecord{PID: 4242} }

func newLoopFixture(t *testing.T, scripts ...childScript) *loopFixture {
	t.Helper()
	paths := newTestPaths(t)
	seedStatus(t, paths, "A")
	dir := t.TempDir()
	fx := &loopFixture{t: t, paths: paths, stepsDir: filepath.Join(dir, "steps"), scripts: scripts, traces: map[string][]string{}}
	fx.spec = &Spec{
		StatusPath:     paths.StatusPath,
		LockPath:       paths.LockPath,
		StatusLockPath: paths.StatusLockPath,
		RunID:          "run-1",
		StepsDir:       fx.stepsDir,
		ScratchDir:     filepath.Join(dir, "scratch"),
		FrictionDir:    filepath.Join(dir, "friction"),
		Hooks:          Hooks{InterruptPolicyFor: func(row string) string { return "policy-" + row }},
		Loop: LoopSpec{
			LockPath:     filepath.Join(fx.stepsDir, "loop.lock"),
			PIDPath:      filepath.Join(fx.stepsDir, "loop.pid"),
			EnvelopePath: filepath.Join(fx.stepsDir, "loop-envelope.json"),
			LogPath:      filepath.Join(fx.stepsDir, "loop.log"),
			Delivered: func(loopID string) string {
				return filepath.Join(fx.stepsDir, "loop-envelope."+loopID+".delivered.json")
			},
			Executable: "lym-fake",
			StopFiles: func(traceID string) (string, string) {
				return filepath.Join(fx.stepsDir, traceID+".trace.log"), filepath.Join(fx.stepsDir, traceID+".stderr.log")
			},
			TraceFiles: func(traceID string) ([]string, error) { return fx.traces[traceID], nil },
			Runner:     fx.run,
			Signals:    func() (<-chan os.Signal, func()) { return nil, func() {} },
		},
	}
	return fx
}

// run is the fixture's ChildRunner: it plays the next script under the trace id the loop put in the child's environment.
func (fx *loopFixture) run(_ context.Context, req ChildRequest) (Child, error) {
	fx.t.Helper()
	fx.mu.Lock()
	index := len(fx.requests)
	fx.requests = append(fx.requests, req)
	fx.mu.Unlock()
	if index >= len(fx.scripts) {
		fx.t.Fatalf("the loop started child %d; the test scripted %d", index+1, len(fx.scripts))
	}
	return fakeChild{waitErr: fx.scripts[index](fx, traceIDOf(req), req)}, nil
}

// traceIDOf is the LYM_TRACE_ID the request's environment carries.
func traceIDOf(req ChildRequest) string {
	for _, entry := range req.Env {
		if id, found := strings.CutPrefix(entry, logger.TraceIDEnv+"="); found {
			return id
		}
	}
	return ""
}

// detachedLoopID is the loop id the fixture's detached half runs under.
const detachedLoopID = "loop-1"

// detachedArgs is the command line of the detached loop process for loopID.
func detachedArgs(loopID string) []string {
	return []string{"--" + UntilStopFlag, "--" + LoopDetachedFlag + "=" + loopID}
}

// execute runs the detached half of `step --until-stop` over the fixture and decodes the envelope it printed.
func (fx *loopFixture) execute() (map[string]any, int) {
	fx.t.Helper()
	return execEnvelope(fx.t, stepCmd(stepTexts(), fx.spec), detachedArgs(detachedLoopID))
}

// childIDs lists the trace ids of the children the loop started, in order.
func (fx *loopFixture) childIDs() []string {
	var ids []string
	for _, req := range fx.requests {
		ids = append(ids, traceIDOf(req))
	}
	return ids
}

func historyOf(length int) []shedengine.HistoryEntry {
	history := make([]shedengine.HistoryEntry, length)
	for i := range history {
		history[i] = shedengine.HistoryEntry{Producer: "A", Outcome: shedengine.Done}
	}
	return history
}

// setStatus rewrites the status file the way the engine would after a step.
func (fx *loopFixture) setStatus(current string, st shedengine.State, history int) {
	fx.t.Helper()
	if err := state.WriteJSON(fx.paths.StatusPath, fx.paths.StatusLockPath, shedengine.Status{CurrentProducer: current, State: st, History: historyOf(history)}); err != nil {
		fx.t.Fatalf("write status: %v", err)
	}
}

func (fx *loopFixture) readStatus() shedengine.Status {
	fx.t.Helper()
	st, found, err := state.ReadJSON[shedengine.Status](fx.paths.StatusPath, fx.paths.StatusLockPath)
	if err != nil || !found {
		fx.t.Fatalf("read status = %v, found %v; want the file", err, found)
	}
	return st
}

// writeRecord stores fields as the child's own record, <traceID>.json in the steps directory.
func (fx *loopFixture) writeRecord(traceID string, fields map[string]any) {
	fx.t.Helper()
	if err := os.MkdirAll(fx.stepsDir, 0o755); err != nil {
		fx.t.Fatalf("mkdir steps: %v", err)
	}
	data, err := json.Marshal(fields)
	if err != nil {
		fx.t.Fatalf("marshal record: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fx.stepsDir, traceID+".json"), data, 0o644); err != nil {
		fx.t.Fatalf("write record: %v", err)
	}
}

func (fx *loopFixture) writeSuccess(traceID string, res shedengine.StepResult) {
	fx.t.Helper()
	fields := StepEnvelope(res, "", fx.paths.StatusPath, "", StepLocations{TraceID: traceID, RunID: "run-1"}, nil)
	fields["ok"] = true
	fx.writeRecord(traceID, fields)
}

func (fx *loopFixture) writeError(traceID, kind, transient, msg string) {
	fx.t.Helper()
	fields := stepErrFields(kind, transient, "", "", StepLocations{TraceID: traceID, RunID: "run-1"})
	fields["ok"] = false
	fields["error"] = msg
	fx.writeRecord(traceID, fields)
}

// continuing is a child whose step succeeded and left the run running at next.
func continuing(next string, history int) childScript {
	return func(fx *loopFixture, traceID string, _ ChildRequest) error {
		fx.writeSuccess(traceID, shedengine.StepResult{Producer: "A", Outcome: shedengine.Done, Next: next, State: shedengine.StateRunning, History: historyOf(history)})
		fx.setStatus(next, shedengine.StateRunning, history)
		return nil
	}
}

// halting is a child whose step succeeded and left the run in st, with reason.
func halting(st shedengine.State, reason string, history int) childScript {
	return func(fx *loopFixture, traceID string, _ ChildRequest) error {
		fx.writeSuccess(traceID, shedengine.StepResult{Producer: "A", Outcome: shedengine.Done, Next: "B", State: st, Reason: reason, History: historyOf(history)})
		fx.setStatus("B", st, history)
		return nil
	}
}

// yielding is a child whose step yielded: it succeeded and left the status file running at the row it found.
func yielding() childScript {
	return func(fx *loopFixture, traceID string, _ ChildRequest) error {
		fx.writeSuccess(traceID, shedengine.StepResult{Producer: "A", Outcome: shedengine.Yield, Next: "A", State: shedengine.StateRunning, History: historyOf(0)})
		return nil
	}
}

// failing is a child whose step ended in an error of kind, leaving the status file running.
func failing(kind, transient, msg string) childScript {
	return func(fx *loopFixture, traceID string, _ ChildRequest) error {
		fx.writeError(traceID, kind, transient, msg)
		return nil
	}
}

func TestLoop_RunsUntilStopAndPrintsOneEnvelope(t *testing.T) {
	tiergate.Require(t, 0)
	stdoutRefusal := func(fx *loopFixture, _ string, req ChildRequest) error {
		var line bytes.Buffer
		output.ErrFields(&line, "arming refused", map[string]any{"kind": KindBootstrap, "trace_file": "/trace/child.log"})
		_, _ = req.Stdout.Write(line.Bytes())
		return errors.New("exit status 1")
	}
	tests := []struct {
		name     string
		scripts  []childScript
		wantStop LoopStop
		wantExit int
		// wantStep is the step part of the envelope when the child left no record to derive it from.
		wantStep map[string]any
		// wantHandBack is the loop's hand_back under a told check that answers true for the producer B, where every halting script leaves the run.
		wantHandBack bool
		// wantRestepHold is the loop's restep_hold under a told check that answers true for the producer B, true for the blocked row only.
		wantRestepHold bool
		// wantStatusLeftAtA is whether the status file must still read running at the row the run was seeded on.
		wantStatusLeftAtA bool
	}{
		{name: "yield", scripts: []childScript{yielding()}, wantStop: LoopStopHalted, wantStatusLeftAtA: true},
		{name: "blocked", scripts: []childScript{continuing("B", 1), halting(shedengine.StateBlocked, shedengine.ReasonBounceBudgetExhausted, 2)}, wantStop: LoopStopHalted, wantHandBack: true, wantRestepHold: true},
		{name: "awaiting", scripts: []childScript{halting(shedengine.StateAwaiting, "", 1)}, wantStop: LoopStopHalted},
		{name: "done", scripts: []childScript{continuing("B", 1), halting(shedengine.StateDone, "", 2)}, wantStop: LoopStopHalted},
		{name: "bare pause", scripts: []childScript{halting(shedengine.StatePaused, "", 1)}, wantStop: LoopStopHalted},
		{name: "stop condition", scripts: []childScript{halting(shedengine.StatePaused, "paused before B, as requested", 1)}, wantStop: LoopStopCondition},
		{name: "busy", scripts: []childScript{failing(KindBusy, "", "run lock held")}, wantStop: LoopStopBusy, wantExit: 1},
		{
			name:     "arming refusal on stdout",
			scripts:  []childScript{stdoutRefusal},
			wantStop: LoopStopError,
			wantExit: 1,
			wantStep: map[string]any{"kind": KindBootstrap, "transient": "", "refusal": "", "run_id": "", "trace_file": "/trace/child.log", "envelope_path": ""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newLoopFixture(t, tt.scripts...)
			fx.spec.HandBack = func(producer, _ string) bool { return producer == "B" }
			fx.spec.RestepHold = func(producer, _ string) bool { return producer == "B" }
			startCalls, childrenAtStart := 0, -1
			fx.spec.Loop.OnStart = func() {
				startCalls++
				fx.mu.Lock()
				childrenAtStart = len(fx.requests)
				fx.mu.Unlock()
			}
			env, code := fx.execute()

			if code != tt.wantExit {
				t.Errorf("exit code = %d; want %d (%v)", code, tt.wantExit, env)
			}
			if startCalls != 1 || childrenAtStart != 0 {
				t.Errorf("OnStart ran %d times with %d children started; want once, before the first child step", startCalls, childrenAtStart)
			}
			loop := loopOf(t, env)
			assertLoopKeys(t, loop, false)
			if loop["stop"] != string(tt.wantStop) || loop["steps"] != float64(len(tt.scripts)) {
				t.Errorf("loop stop/steps = %v/%v; want %s/%d", loop["stop"], loop["steps"], tt.wantStop, len(tt.scripts))
			}
			if loop["hand_back"] != tt.wantHandBack {
				t.Errorf("loop hand_back = %v; want %v", loop["hand_back"], tt.wantHandBack)
			}
			if loop["restep_hold"] != tt.wantRestepHold {
				t.Errorf("loop restep_hold = %v; want %v", loop["restep_hold"], tt.wantRestepHold)
			}

			if st := fx.readStatus(); tt.wantStatusLeftAtA && (st.State != shedengine.StateRunning || st.CurrentProducer != "A") {
				t.Errorf("status after the loop = %s at %s; want running at A, left as it was", st.State, st.CurrentProducer)
			}

			ids := fx.childIDs()
			wantStep := tt.wantStep
			if wantStep == nil {
				recordPath := filepath.Join(fx.stepsDir, ids[len(ids)-1]+".json")
				data, err := os.ReadFile(recordPath)
				if err != nil {
					t.Fatalf("read the stop step's record: %v", err)
				}
				var full map[string]any
				if err := json.Unmarshal(data, &full); err != nil {
					t.Fatalf("decode the stop step's record: %v", err)
				}
				if full["ok"] == true {
					wantStep = shortStepEnvelope(full, recordPath)
				} else {
					wantStep = shortStepErrFields(full, recordPath)
				}
			}
			stepKeys := map[string]any{}
			for key, value := range env {
				if key != "loop" && key != "ok" && key != "error" {
					stepKeys[key] = value
				}
			}
			if !reflect.DeepEqual(stepKeys, wantStep) {
				t.Errorf("step keys = %v; want the stop step's short envelope %v", stepKeys, wantStep)
			}

			written, found := readLoopEnvelopeFile(fx.spec.Loop.EnvelopePath)
			var fromFile map[string]any
			if !found || written.LoopID != detachedLoopID || json.Unmarshal(written.Envelope, &fromFile) != nil || !reflect.DeepEqual(fromFile, env) {
				t.Errorf("loop envelope file = %+v, found %v; want the printed envelope %v under loop id %s", written, found, env, detachedLoopID)
			}
			if _, err := os.Stat(fx.spec.Loop.PIDPath); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the loop left its pid file behind (stat err %v); it removes it once its envelope is written", err)
			}

			if _, err := os.Stat(filepath.Join(fx.stepsDir, logger.TraceID()+inflightSuffix)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the invoking process kept an in-flight record (stat err %v); the loop branch must return before writing one", err)
			}
			seen := map[string]bool{}
			for _, req := range fx.requests {
				id := traceIDOf(req)
				if id == "" || id == logger.TraceID() || seen[id] {
					t.Errorf("child trace id %q is empty, repeated or the loop's own", id)
				}
				seen[id] = true
				if !reflect.DeepEqual(req.Argv, []string{"lym-fake"}) {
					t.Errorf("child argv = %v; want the executable alone, the loop's own flag dropped", req.Argv)
				}
			}
		})
	}
}

// TestLoop_ReconcilesOrphanedStepsBeforeTheFirstChild covers ReconcileOrphanedSteps.
// Every loop calls it once before its first child, whatever its status reads.
// The loop writes a non-empty note to the loop log.
func TestLoop_ReconcilesOrphanedStepsBeforeTheFirstChild(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name        string
		state       shedengine.State
		statusError string
		note        string
		wantMark    bool
	}{
		{"a failed run whose error names no interrupted stop is reconciled", shedengine.StateFailed, "producer failed", "stopped shuttle runs: a:1:plan", true},
		{"a running run is reconciled", shedengine.StateRunning, "", "stopped shuttle runs: a:1:plan", true},
		{"an empty note writes no mark", shedengine.StateRunning, "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string
			fx := newLoopFixture(t, func(*loopFixture, string, ChildRequest) error {
				calls = append(calls, "run")
				return errors.New("exit status 3")
			})
			status := shedengine.Status{CurrentProducer: "A", State: tt.state, Error: tt.statusError, History: historyOf(0)}
			if err := state.WriteJSON(fx.paths.StatusPath, fx.paths.StatusLockPath, status); err != nil {
				t.Fatalf("write status: %v", err)
			}
			fx.spec.Loop.ReconcileOrphanedSteps = func() string {
				calls = append(calls, "reconcile")
				return tt.note
			}

			fx.execute()

			if want := []string{"reconcile", "run"}; !reflect.DeepEqual(calls, want) {
				t.Errorf("calls = %v; want %v", calls, want)
			}
			// A loop that wrote no mark and ran no child with output leaves no log file.
			log, err := os.ReadFile(fx.spec.Loop.LogPath)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("read the loop log: %v", err)
			}
			if got := strings.Contains(string(log), "reconciled the steps whose process is gone: stopped shuttle runs: a:1:plan"); got != tt.wantMark {
				t.Errorf("loop log holds the reconcile mark = %v; want %v; log: %s", got, tt.wantMark, log)
			}
		})
	}
}

func TestLoop_InterruptedChildFillsTheErrorForm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("child ends without an envelope", func(t *testing.T) {
		var hookArgs []string
		var traceFile string
		var orphaned []string
		fx := newLoopFixture(t, func(fx *loopFixture, traceID string, _ ChildRequest) error {
			traceFile = filepath.Join(t.TempDir(), "trace-"+traceID+".log")
			if err := os.WriteFile(traceFile, []byte("time=t level=INFO msg=started\n"), 0o644); err != nil {
				t.Fatalf("write trace: %v", err)
			}
			fx.traces[traceID] = []string{traceFile}
			return errors.New("exit status 3")
		})
		fx.spec.Loop.OnStepOrphaned = func(traceID string) string {
			orphaned = append(orphaned, traceID)
			return "stopped shuttle runs: a:1:plan"
		}
		fx.spec.Hooks.AfterInterrupt = func(_ context.Context, producer, cause, file string) string {
			hookArgs = []string{producer, cause, file}
			return "reflected"
		}

		env, code := fx.execute()

		id := fx.childIDs()[0]
		if !reflect.DeepEqual(orphaned, []string{id}) {
			t.Errorf("OnStepOrphaned trace ids = %v; want one call with the child's trace id %s", orphaned, id)
		}
		wantText := "shedverbs: step A interrupted (exited: exit status 3; command: lym-fake; stopped shuttle runs: a:1:plan); way forward: read loop.trace_copy and loop.stderr_path, apply the interrupted rule under loop.interrupt_policy, then re-run lym shed step run-1 --until-stop"
		recordPath := filepath.Join(fx.stepsDir, id+".json")
		if code != 1 || env["kind"] != KindInterrupted || env["error"] != wantText || env["transient"] != "" || env["run_id"] != "run-1" {
			t.Errorf("exit/kind/error/transient/run_id = %d/%v/%v/%v/%v; want 1/%s/%q/empty/run-1", code, env["kind"], env["error"], env["transient"], env["run_id"], KindInterrupted, wantText)
		}
		if env["trace_file"] != traceFile || env["friction"] != "reflected" || env["envelope_path"] != recordPath {
			t.Errorf("trace_file/friction/envelope_path = %v/%v/%v; want %s/reflected/%s", env["trace_file"], env["friction"], env["envelope_path"], traceFile, recordPath)
		}
		if !reflect.DeepEqual(hookArgs, []string{"A", "exited: exit status 3; command: lym-fake; stopped shuttle runs: a:1:plan", traceFile}) {
			t.Errorf("AfterInterrupt args = %v; want the stop row, the cause and the first trace file", hookArgs)
		}

		data, err := os.ReadFile(recordPath)
		if err != nil {
			t.Fatalf("read the interrupted record: %v", err)
		}
		var record map[string]any
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatalf("decode the interrupted record: %v", err)
		}
		wantRecord := map[string]any{
			"ok": false, "error": wantText, "kind": KindInterrupted, "transient": "", "refusal": "", "friction": "reflected",
			"trace_file": traceFile, "friction_dir": fx.spec.FrictionDir, "scratch_dir": fx.spec.ScratchDir, "trace_id": id, "run_id": "run-1",
		}
		if !reflect.DeepEqual(record, wantRecord) {
			t.Errorf("interrupted record = %v; want the full error form %v", record, wantRecord)
		}

		st := fx.readStatus()
		if st.State != shedengine.StateFailed || st.Error != wantText {
			t.Errorf("status state/error = %s/%q; want failed with the way-forward text", st.State, st.Error)
		}
		loop := loopOf(t, env)
		_, wantStderr := fx.spec.Loop.StopFiles(id)
		if loop["stop"] != string(LoopStopInterrupted) || loop["state"] != "failed" || loop["interrupt_policy"] != "policy-A" || loop["stderr_path"] != wantStderr {
			t.Errorf("loop stop/state/interrupt_policy/stderr_path = %v/%v/%v/%v; want interrupted/failed/policy-A/%s", loop["stop"], loop["state"], loop["interrupt_policy"], loop["stderr_path"], wantStderr)
		}
	})

	t.Run("child crashes with no trace after moving the run on", func(t *testing.T) {
		var stderrPath string
		fx := newLoopFixture(t, func(fx *loopFixture, traceID string, _ ChildRequest) error {
			fx.setStatus("B", shedengine.StateRunning, 1)
			_, stderrPath = fx.spec.Loop.StopFiles(traceID)
			crash := "time=t level=WARN msg=retrying\nruntime: failed to create new OS thread\nfatal error: newosproc\n\ngoroutine 1 [running]:\nmain.main()\n"
			if err := os.MkdirAll(filepath.Dir(stderrPath), 0o755); err != nil {
				t.Fatalf("create the stderr directory: %v", err)
			}
			if err := os.WriteFile(stderrPath, []byte(crash), 0o644); err != nil {
				t.Fatalf("write stderr: %v", err)
			}
			return errors.New("exit status 2")
		})
		var hookArgs []string
		var hookState shedengine.State
		fx.spec.Hooks.AfterInterrupt = func(_ context.Context, producer, cause, file string) string {
			hookArgs = []string{producer, cause, file}
			hookState = fx.readStatus().State
			return ""
		}

		env, _ := fx.execute()

		wantCause := "exited: exit status 2; command: lym-fake; stderr: runtime: failed to create new OS thread | fatal error: newosproc | goroutine 1 [running]:"
		if !reflect.DeepEqual(hookArgs, []string{"B", wantCause, stderrPath}) {
			t.Errorf("AfterInterrupt args = %q; want the row the status names, the cause with the crash lines and the stderr file", hookArgs)
		}
		if hookState != shedengine.StateFailed {
			t.Errorf("status state at the hook = %s; want failed, written before the hook", hookState)
		}
		if env["trace_file"] != stderrPath {
			t.Errorf("trace_file = %v; want the captured stderr %s", env["trace_file"], stderrPath)
		}
		if st := fx.readStatus(); st.CurrentProducer != "B" || !strings.Contains(st.Error, "step B interrupted (") {
			t.Errorf("status current/error = %s/%q; want B blamed", st.CurrentProducer, st.Error)
		}
	})

	t.Run("the loop panics while stepping", func(t *testing.T) {
		fx := newLoopFixture(t, func(*loopFixture, string, ChildRequest) error { panic("boom") })
		var cause string
		fx.spec.Hooks.AfterInterrupt = func(_ context.Context, _, gotCause, _ string) string {
			cause = gotCause
			return ""
		}

		env, code := fx.execute()

		wantText := "shedverbs: step A interrupted (loop-panicked: boom); way forward: read loop.trace_copy and loop.stderr_path, apply the interrupted rule under loop.interrupt_policy, then re-run lym shed step run-1 --until-stop"
		if code != 1 || env["kind"] != KindInterrupted || env["error"] != wantText || cause != "loop-panicked: boom" {
			t.Errorf("exit/kind/error/hook cause = %d/%v/%v/%q; want the interrupted loop-panicked stop", code, env["kind"], env["error"], cause)
		}
		if st := fx.readStatus(); st.State != shedengine.StateFailed || st.Error != wantText {
			t.Errorf("status state/error = %s/%q; want failed with the stop's text", st.State, st.Error)
		}
		if written, found := readLoopEnvelopeFile(fx.spec.Loop.EnvelopePath); !found || written.LoopID != detachedLoopID {
			t.Errorf("loop envelope file = %+v, found %v; want the stop written under %s", written, found, detachedLoopID)
		}
		if fileExists(fx.spec.Loop.PIDPath) {
			t.Errorf("the loop left its pid file behind; it removes it once its envelope is written")
		}
	})

	t.Run("the loop panics with a child in flight", func(t *testing.T) {
		var orphaned []string
		var cause string
		fx := newLoopFixture(t, func(*loopFixture, string, ChildRequest) error { return nil })
		// The clock is read after the child's process tree is recorded and before the child exits.
		fx.spec.Loop.Now = func() time.Time { panic("boom") }
		fx.spec.Loop.OnStepOrphaned = func(traceID string) string {
			orphaned = append(orphaned, traceID)
			return "stopped shuttle runs: a:1:plan"
		}
		fx.spec.Hooks.AfterInterrupt = func(_ context.Context, _, gotCause, _ string) string {
			cause = gotCause
			return ""
		}

		_, code := fx.execute()

		id := fx.childIDs()[0]
		if !reflect.DeepEqual(orphaned, []string{id}) {
			t.Errorf("OnStepOrphaned trace ids = %v; want one call with the in-flight child's trace id %s", orphaned, id)
		}
		if want := "loop-panicked: boom; stopped shuttle runs: a:1:plan"; code != 1 || cause != want {
			t.Errorf("exit/hook cause = %d/%q; want 1/%q", code, cause, want)
		}
	})

	t.Run("an empty orphaned note leaves the cause bare", func(t *testing.T) {
		var cause string
		fx := newLoopFixture(t, func(*loopFixture, string, ChildRequest) error { return errors.New("exit status 3") })
		fx.spec.Loop.OnStepOrphaned = func(string) string { return "" }
		fx.spec.Hooks.AfterInterrupt = func(_ context.Context, _, gotCause, _ string) string {
			cause = gotCause
			return ""
		}

		fx.execute()

		if want := "exited: exit status 3; command: lym-fake"; cause != want {
			t.Errorf("AfterInterrupt cause = %q; want %q with no trailing separator", cause, want)
		}
	})

	t.Run("child dies leaving the status without a producer", func(t *testing.T) {
		fx := newLoopFixture(t, func(fx *loopFixture, _ string, _ ChildRequest) error {
			fx.setStatus("", shedengine.StateRunning, 1)
			return errors.New("exit status 2")
		})
		var hookProducer string
		fx.spec.Hooks.AfterInterrupt = func(_ context.Context, producer, _, _ string) string {
			hookProducer = producer
			return ""
		}

		env, _ := fx.execute()

		if hookProducer != "A" || !strings.Contains(fmt.Sprint(env["error"]), "step A interrupted (") {
			t.Errorf("hook producer/error = %q/%v; want the row read before the child, A, blamed", hookProducer, env["error"])
		}
	})

	t.Run("status file unreadable after the child exited", func(t *testing.T) {
		fx := newLoopFixture(t, func(fx *loopFixture, _ string, _ ChildRequest) error {
			if err := os.WriteFile(fx.paths.StatusPath, []byte("{"), 0o644); err != nil {
				t.Fatalf("corrupt the status file: %v", err)
			}
			return errors.New("exit status 2")
		})
		var hookProducer string
		fx.spec.Hooks.AfterInterrupt = func(_ context.Context, producer, _, _ string) string {
			hookProducer = producer
			return ""
		}

		env, _ := fx.execute()

		if hookProducer != "A" || !strings.Contains(fmt.Sprint(env["error"]), "step A interrupted (") {
			t.Errorf("hook producer/error = %q/%v; want the row read before the child, A, blamed", hookProducer, env["error"])
		}
	})

	t.Run("child leaves an empty stderr and no trace file", func(t *testing.T) {
		var stderrPath string
		fx := newLoopFixture(t, func(fx *loopFixture, traceID string, _ ChildRequest) error {
			_, stderrPath = fx.spec.Loop.StopFiles(traceID)
			if err := os.MkdirAll(filepath.Dir(stderrPath), 0o755); err != nil {
				t.Fatalf("create the stderr directory: %v", err)
			}
			if err := os.WriteFile(stderrPath, nil, 0o644); err != nil {
				t.Fatalf("write stderr: %v", err)
			}
			return errors.New("exit status 2")
		})

		env, _ := fx.execute()

		if env["trace_file"] != "" {
			t.Errorf("trace_file = %v; want none for an empty stderr %s", env["trace_file"], stderrPath)
		}
	})

	t.Run("loop without stop files has no trace file to name", func(t *testing.T) {
		fx := newLoopFixture(t, func(*loopFixture, string, ChildRequest) error { return errors.New("exit status 2") })
		fx.spec.Loop.StopFiles = nil

		env, _ := fx.execute()

		if env["kind"] != KindInterrupted || env["trace_file"] != "" {
			t.Errorf("kind/trace_file = %v/%v; want an interrupted stop with no trace file", env["kind"], env["trace_file"])
		}
	})

	t.Run("child dies before its resume write over a paused run", func(t *testing.T) {
		fx := newLoopFixture(t, func(*loopFixture, string, ChildRequest) error { return errors.New("exit status 2") })
		if err := state.WriteJSON(fx.paths.StatusPath, fx.paths.StatusLockPath, shedengine.Status{CurrentProducer: "A", State: shedengine.StatePaused, PauseReason: "goto to A by orch", History: historyOf(1)}); err != nil {
			t.Fatalf("write status: %v", err)
		}
		var hookProducer string
		fx.spec.Hooks.AfterInterrupt = func(_ context.Context, producer, _, _ string) string {
			hookProducer = producer
			return ""
		}

		env, _ := fx.execute()

		if st := fx.readStatus(); st.State != shedengine.StatePaused || st.PauseReason != "goto to A by orch" {
			t.Errorf("status state/pause_reason = %s/%q; want the pause left as found", st.State, st.PauseReason)
		}
		loop := loopOf(t, env)
		if loop["state"] != "paused" || loop["pause_reason"] != "goto to A by orch" {
			t.Errorf("loop state/pause_reason = %v/%v; want paused/goto to A by orch", loop["state"], loop["pause_reason"])
		}
		if hookProducer != "A" || env["trace_file"] != "" {
			t.Errorf("hook producer/trace_file = %s/%v; want A and no trace file", hookProducer, env["trace_file"])
		}
	})

	t.Run("status file vanishes between steps", func(t *testing.T) {
		fx := newLoopFixture(t, func(fx *loopFixture, traceID string, req ChildRequest) error {
			if err := continuing("B", 1)(fx, traceID, req); err != nil {
				return err
			}
			return os.Remove(fx.paths.StatusPath)
		})

		fx.spec.MissingStatusWayForward = "way forward: told reseed"
		var hookArgs []string
		fx.spec.Hooks.AfterInterrupt = func(_ context.Context, producer, cause, file string) string {
			hookArgs = []string{producer, cause, file}
			return ""
		}

		env, code := fx.execute()

		logPath := fx.spec.Loop.LogPath
		wantText := "shedverbs: step B interrupted (status-missing); status file " + fx.paths.StatusPath + ", loop log " + logPath + "; way forward: told reseed"
		if code != 1 || env["kind"] != KindInterrupted || env["error"] != wantText {
			t.Errorf("exit/kind/error = %d/%v/%v; want an interrupted stop with %q", code, env["kind"], env["error"], wantText)
		}
		if env["trace_file"] != logPath || !reflect.DeepEqual(hookArgs, []string{"B", "status-missing", logPath}) {
			t.Errorf("trace_file/hook args = %v/%v; want the loop log %s for both", env["trace_file"], hookArgs, logPath)
		}
		if _, err := os.Stat(fx.paths.StatusPath); !os.IsNotExist(err) {
			t.Errorf("status file stat error = %v; want it still absent", err)
		}
		if len(fx.requests) != 1 {
			t.Errorf("children started = %d; want the loop to stop without starting another", len(fx.requests))
		}
	})

	t.Run("an undecodable status file stops without a re-read", func(t *testing.T) {
		fx := newLoopFixture(t, func(fx *loopFixture, traceID string, req ChildRequest) error {
			if err := continuing("B", 1)(fx, traceID, req); err != nil {
				return err
			}
			return os.WriteFile(fx.paths.StatusPath, []byte("{"), 0o644)
		})

		env, code := fx.execute()

		text := fmt.Sprint(env["error"])
		for _, want := range []string{"(status-unreadable: ", "decode failed", "with a lym binary that decodes the status file", "report the stop to the run's parent"} {
			if !strings.Contains(text, want) {
				t.Errorf("error %q lacks %q", text, want)
			}
		}
		if code != 1 || env["trace_file"] != fx.spec.Loop.LogPath {
			t.Errorf("exit/trace_file = %d/%v; want 1 and the loop log %s", code, env["trace_file"], fx.spec.Loop.LogPath)
		}
		if data, err := os.ReadFile(fx.paths.StatusPath); err != nil || string(data) != "{" {
			t.Errorf("status file = %q, %v; want it left as found", data, err)
		}
		if _, restepped := loopOf(t, env)["restep"]; restepped || len(fx.requests) != 1 {
			t.Errorf("restep present %v, children started %d; want no re-step and one child", restepped, len(fx.requests))
		}
	})

	t.Run("a read error that fails its re-read stops", func(t *testing.T) {
		fx := newLoopFixture(t)
		fx.spec.Loop.ReadStatus = func(string, string) (shedengine.Status, bool, error) {
			return shedengine.Status{}, false, errors.New("read lock unavailable")
		}

		env, code := fx.execute()

		text := fmt.Sprint(env["error"])
		for _, want := range []string{"status-unreadable: read lock unavailable", "way forward: re-run lym shed step run-1 --until-stop"} {
			if !strings.Contains(text, want) {
				t.Errorf("error %q lacks %q", text, want)
			}
		}
		if code != 1 || env["trace_file"] != fx.spec.Loop.LogPath || len(fx.requests) != 0 {
			t.Errorf("exit/trace_file/children = %d/%v/%d; want 1, the loop log %s and no child", code, env["trace_file"], len(fx.requests), fx.spec.Loop.LogPath)
		}
		restep, _ := loopOf(t, env)["restep"].(map[string]any)
		if restep["error"] != "status-unreadable: read lock unavailable" {
			t.Errorf("loop.restep = %v; want it to name the read error", restep)
		}
		// Only the skipped failed write leaves the readable file running.
		if st := fx.readStatus(); st.State != shedengine.StateRunning || st.CurrentProducer != "A" {
			t.Errorf("status = %s at %s; want running at A", st.State, st.CurrentProducer)
		}
	})

	t.Run("a read error that clears on the re-read steps on", func(t *testing.T) {
		fx := newLoopFixture(t, halting(shedengine.StateDone, "", 1))
		reads := 0
		fx.spec.Loop.ReadStatus = func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
			reads++
			if reads == 1 {
				return shedengine.Status{}, false, errors.New("read lock unavailable")
			}
			return readStatusAt(statusPath, statusLockPath)
		}

		env, _ := fx.execute()

		loop := loopOf(t, env)
		restep, _ := loop["restep"].(map[string]any)
		if loop["stop"] != string(LoopStopHalted) || len(fx.requests) != 1 || restep["error"] != "status-unreadable: read lock unavailable" {
			t.Errorf("stop/children/restep = %v/%d/%v; want halted, one child and a re-step naming the read error", loop["stop"], len(fx.requests), restep)
		}
	})

	t.Run("a read error after a used re-step stops without a re-read", func(t *testing.T) {
		fx := newLoopFixture(t, failing(KindProducer, string(shedengine.TransientGitTransport), "child failure"))
		reads := 0
		fx.spec.Loop.ReadStatus = func(statusPath, statusLockPath string) (shedengine.Status, bool, error) {
			reads++
			if reads == 1 {
				return readStatusAt(statusPath, statusLockPath)
			}
			return shedengine.Status{}, false, errors.New("read lock unavailable")
		}

		env, _ := fx.execute()

		restep, _ := loopOf(t, env)["restep"].(map[string]any)
		if !strings.Contains(fmt.Sprint(env["error"]), "status-unreadable: read lock unavailable") || len(fx.requests) != 1 || restep["error"] != "child failure" {
			t.Errorf("error/children/restep = %v/%d/%v; want the read error stop after one child, with the re-step naming the child's failure", env["error"], len(fx.requests), restep)
		}
	})
}

func TestLoop_ChildStartRetriesABusyExecutable(t *testing.T) {
	tiergate.Require(t, 0)
	busy := &fs.PathError{Op: "fork/exec", Path: "lym-fake", Err: syscall.ETXTBSY}
	const busyMeaning = "; the executable was open for writing, as while a deploy replaces it in place"
	diesWithoutTrace := func(*loopFixture, string, ChildRequest) error { return errors.New("exit status 1") }
	tests := []struct {
		name      string
		refusals  int
		refusal   error
		sleepErr  error
		script    childScript
		wantTries int
		wantWaits []time.Duration
		wantCause string
		wantStop  LoopStop
		// loopTrace is how the spec names the loop's own trace file: the real path, nil, or a function returning "".
		loopTrace string
		// wantTrace is the trace_file an interrupted stop records.
		wantTrace string
	}{
		{
			name:      "BusyThenStarted",
			refusals:  2,
			refusal:   busy,
			wantTries: 3,
			wantWaits: []time.Duration{100 * time.Millisecond, 200 * time.Millisecond},
			wantStop:  LoopStopHalted,
		},
		{
			name:      "BusyOnEveryTry",
			refusals:  childStartBusyAttempts,
			refusal:   busy,
			wantTries: childStartBusyAttempts,
			wantWaits: []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond},
			wantCause: fmt.Sprintf("start-failed after %d tries: fork/exec lym-fake: text file busy%s", childStartBusyAttempts, busyMeaning),
			wantStop:  LoopStopInterrupted,
			loopTrace: "path",
			wantTrace: "path",
		},
		{
			name:      "WaitEndedBeforeTheLastTry",
			refusals:  childStartBusyAttempts,
			refusal:   busy,
			sleepErr:  errors.New("context canceled"),
			wantTries: 1,
			wantWaits: []time.Duration{100 * time.Millisecond},
			wantCause: "start-failed after 1 tries: fork/exec lym-fake: text file busy" + busyMeaning,
			wantStop:  LoopStopInterrupted,
			loopTrace: "path",
			wantTrace: "path",
		},
		{
			name:      "OtherStartErrorNotRetried",
			refusals:  1,
			refusal:   &fs.PathError{Op: "fork/exec", Path: "lym-fake", Err: syscall.ENOENT},
			wantTries: 1,
			wantCause: "start-failed after 1 tries: fork/exec lym-fake: no such file or directory",
			wantStop:  LoopStopInterrupted,
			loopTrace: "path",
			wantTrace: "path",
		},
		{
			name:      "StartedChildDiesWithoutTrace",
			script:    diesWithoutTrace,
			wantTries: 1,
			wantCause: "exited: exit status 1; command: lym-fake",
			wantStop:  LoopStopInterrupted,
			loopTrace: "path",
			wantTrace: "path",
		},
		{
			name:      "NoLoopTraceFileNamed",
			script:    diesWithoutTrace,
			wantTries: 1,
			wantCause: "exited: exit status 1; command: lym-fake",
			wantStop:  LoopStopInterrupted,
			loopTrace: "nil",
		},
		{
			name:      "LoopTraceFileNamedEmpty",
			script:    diesWithoutTrace,
			wantTries: 1,
			wantCause: "exited: exit status 1; command: lym-fake",
			wantStop:  LoopStopInterrupted,
			loopTrace: "empty",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := tt.script
			if script == nil {
				script = halting(shedengine.StateDone, "", 1)
			}
			fx := newLoopFixture(t, script)
			tries := 0
			fx.spec.Loop.Runner = func(ctx context.Context, req ChildRequest) (Child, error) {
				tries++
				if tries <= tt.refusals {
					return nil, tt.refusal
				}
				return fx.run(ctx, req)
			}
			var waits []time.Duration
			fx.spec.Loop.Sleep = func(_ context.Context, delay time.Duration) error {
				waits = append(waits, delay)
				return tt.sleepErr
			}
			loopTrace := filepath.Join(t.TempDir(), "loop-trace.log")
			switch tt.loopTrace {
			case "path":
				fx.spec.Loop.LoopTraceFile = func() string { return loopTrace }
			case "empty":
				fx.spec.Loop.LoopTraceFile = func() string { return "" }
			}
			wantTrace := ""
			if tt.wantTrace == "path" {
				wantTrace = loopTrace
			}
			var hookCause, hookTrace string
			fx.spec.Hooks.AfterInterrupt = func(_ context.Context, _, cause, file string) string {
				hookCause, hookTrace = cause, file
				return ""
			}

			env, _ := fx.execute()

			if tries != tt.wantTries {
				t.Errorf("child starts = %d; want %d", tries, tt.wantTries)
			}
			if !reflect.DeepEqual(waits, tt.wantWaits) {
				t.Errorf("waits between starts = %v; want %v", waits, tt.wantWaits)
			}
			if stop := loopOf(t, env)["stop"]; stop != string(tt.wantStop) {
				t.Errorf("loop stop = %v; want %s", stop, tt.wantStop)
			}
			if tt.wantStop != LoopStopInterrupted {
				return
			}
			gotTrace, _ := env["trace_file"].(string)
			if hookCause != tt.wantCause || hookTrace != wantTrace || gotTrace != wantTrace {
				t.Errorf("AfterInterrupt cause/trace, envelope trace_file = %q/%q, %q; want %q and trace %q", hookCause, hookTrace, gotTrace, tt.wantCause, wantTrace)
			}
		})
	}
}

func TestLoop_TransientRestepOnce(t *testing.T) {
	tiergate.Require(t, 0)
	const class = string(shedengine.TransientGitTransport)
	tests := []struct {
		name       string
		scripts    []childScript
		wantStop   LoopStop
		wantRestep string
		// wantRestepRow is the producer the re-step names; empty means the first row, A.
		wantRestepRow string
		wantStatus    shedengine.State
		wantStatusEr  string
	}{
		{
			name:       "passing re-step",
			scripts:    []childScript{failing(KindProducer, class, "first failure"), continuing("B", 1), halting(shedengine.StateDone, "", 2)},
			wantStop:   LoopStopHalted,
			wantRestep: "first failure",
			wantStatus: shedengine.StateDone,
		},
		{
			name:         "failing re-step reports both failures",
			scripts:      []childScript{failing(KindProducer, class, "first failure"), failing(KindProducer, class, "second failure")},
			wantStop:     LoopStopError,
			wantRestep:   "first failure",
			wantStatus:   shedengine.StateFailed,
			wantStatusEr: "second failure",
		},
		{
			name: "re-step after an intervening success",
			scripts: []childScript{
				failing(KindProducer, class, "first failure"), continuing("B", 1),
				failing(KindProducer, class, "later failure"), halting(shedengine.StateDone, "", 2),
			},
			wantStop:      LoopStopHalted,
			wantRestep:    "later failure",
			wantRestepRow: "B",
			wantStatus:    shedengine.StateDone,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newLoopFixture(t, tt.scripts...)
			env, _ := fx.execute()

			loop := loopOf(t, env)
			assertLoopKeys(t, loop, true)
			if loop["stop"] != string(tt.wantStop) || loop["steps"] != float64(len(tt.scripts)) {
				t.Errorf("loop stop/steps = %v/%v; want %s/%d", loop["stop"], loop["steps"], tt.wantStop, len(tt.scripts))
			}
			wantRow := cmp.Or(tt.wantRestepRow, "A")
			wantRestep := map[string]any{"producer": wantRow, "error": tt.wantRestep, "transient": class}
			if !reflect.DeepEqual(loop["restep"], wantRestep) {
				t.Errorf("loop.restep = %v; want %v", loop["restep"], wantRestep)
			}
			st := fx.readStatus()
			if st.State != tt.wantStatus {
				t.Errorf("status state = %s; want %s", st.State, tt.wantStatus)
			}
			if tt.wantStatusEr != "" && (st.Error != tt.wantStatusEr || st.Transient != class) {
				t.Errorf("status error/transient = %q/%q; want the second failure %q with class %q", st.Error, st.Transient, tt.wantStatusEr, class)
			}
			if tt.wantStop == LoopStopError && env["error"] != tt.wantStatusEr {
				t.Errorf("envelope error = %v; want the second failure %q", env["error"], tt.wantStatusEr)
			}
		})
	}
}

// TestLoop_ClassLeftToTheDriverIsNotRestepped pins that the loop ends at the first failure of a class left to the driver.
// Another transient class under the same spec keeps its one re-step.
func TestLoop_ClassLeftToTheDriverIsNotRestepped(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name         string
		class        shedengine.TransientClass
		wantChildren int
	}{
		{name: "a refused board claim", class: shedengine.TransientBoardClaim, wantChildren: 1},
		{name: "a class not left to the driver", class: shedengine.TransientGitTransport, wantChildren: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			failure := failing(KindProducer, string(tt.class), "failure")
			fx := newLoopFixture(t, failure, failure)
			fx.spec.Loop.LeavesToDriver = shedengine.TransientClass.DriverBounded

			env, _ := fx.execute()

			loop := loopOf(t, env)
			assertLoopKeys(t, loop, tt.wantChildren > 1)
			if loop["stop"] != string(LoopStopError) || len(fx.requests) != tt.wantChildren {
				t.Errorf("loop stop/children = %v/%d; want %s/%d", loop["stop"], len(fx.requests), LoopStopError, tt.wantChildren)
			}
		})
	}
}

func TestLoop_FailureStopLeavesStatusFailedUnlessBusy(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("an error stop writes failed", func(t *testing.T) {
		fx := newLoopFixture(t, failing(KindProducer, "", "boom"))

		env, _ := fx.execute()

		st := fx.readStatus()
		if st.State != shedengine.StateFailed || st.Error != "boom" {
			t.Errorf("status state/error = %s/%q; want failed/boom", st.State, st.Error)
		}
		if loop := loopOf(t, env); loop["stop"] != string(LoopStopError) || loop["state"] != "failed" {
			t.Errorf("loop stop/state = %v/%v; want error/failed", loop["stop"], loop["state"])
		}
	})

	t.Run("a failed write of the stop makes it a hard stop naming the write error", func(t *testing.T) {
		fx := newLoopFixture(t, func(fx *loopFixture, traceID string, _ ChildRequest) error {
			fx.writeError(traceID, KindProducer, string(shedengine.TransientBoardClaim), "boom")
			return os.WriteFile(fx.paths.StatusPath, []byte("{"), 0o644)
		})
		fx.spec.Loop.LeavesToDriver = shedengine.TransientClass.DriverBounded

		env, code := fx.execute()

		text := fmt.Sprint(env["error"])
		wantPrefix := "shedverbs: could not record the failed stop of run run-1, so status file " + fx.paths.StatusPath + " does not record it: shedengine: read status file "
		wantSuffix := "; unrecorded stop: boom; way forward: report the stop to the run's parent with the status file and the loop log " + fx.spec.Loop.LogPath + " before any re-run of lym shed step run-1 --until-stop"
		if !strings.HasPrefix(text, wantPrefix) || !strings.HasSuffix(text, wantSuffix) {
			t.Errorf("error = %q; want it to open with %q and end with %q", text, wantPrefix, wantSuffix)
		}
		if loop := loopOf(t, env); code != 1 || env["kind"] != "" || env["transient"] != "" || loop["stop"] != string(LoopStopError) {
			t.Errorf("exit/kind/transient/stop = %d/%v/%v/%v; want 1, no kind, no transient class and the error stop", code, env["kind"], env["transient"], loop["stop"])
		}
		if data, err := os.ReadFile(fx.paths.StatusPath); err != nil || string(data) != "{" {
			t.Errorf("status file = %q, %v; want it left as found", data, err)
		}
	})

	t.Run("another holder of the run lock makes the stop busy and writes nothing", func(t *testing.T) {
		fx := newLoopFixture(t, failing(KindProducer, "", "boom"))
		held, locked, err := lock.TryAcquireWriteLock(fx.paths.LockPath)
		if err != nil || !locked {
			t.Fatalf("hold the run lock = %v, locked %v; want held", err, locked)
		}
		t.Cleanup(func() { _ = held.Release() })

		env, _ := fx.execute()

		if st := fx.readStatus(); st.State != shedengine.StateRunning {
			t.Errorf("status state = %s; want running, untouched", st.State)
		}
		if loop := loopOf(t, env); loop["stop"] != string(LoopStopBusy) || loop["state"] != "running" {
			t.Errorf("loop stop/state = %v/%v; want busy/running", loop["stop"], loop["state"])
		}
	})
}

func TestLoop_StopDetailAndTraceCopy(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name  string
		lines int
		width int
	}{
		{name: "more lines than the line budget", lines: 60, width: 20},
		{name: "more bytes than the byte budget", lines: 10, width: 2000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var olderFile, newerFile string
			stopScript := func(fx *loopFixture, traceID string, _ ChildRequest) error {
				dir := t.TempDir()
				var older strings.Builder
				for i := range tt.lines {
					fmt.Fprintf(&older, "time=t level=WARN msg=warn-%d %s\n", i, strings.Repeat("x", tt.width))
				}
				olderFile, newerFile = filepath.Join(dir, "older.log"), filepath.Join(dir, "newer.log")
				if err := os.WriteFile(olderFile, []byte(older.String()), 0o644); err != nil {
					t.Fatalf("write older trace: %v", err)
				}
				if err := os.WriteFile(newerFile, []byte("time=t level=ERROR msg=last-error\n"), 0o644); err != nil {
					t.Fatalf("write newer trace: %v", err)
				}
				fx.traces[traceID] = []string{olderFile, newerFile}
				fx.writeError(traceID, KindProducer, "", "boom")
				return nil
			}
			fx := newLoopFixture(t, continuing("B", 1), stopScript)

			var printed bytes.Buffer
			clihelp.Execute(stepCmd(stepTexts(), fx.spec), &printed, detachedArgs(detachedLoopID))

			if lines := strings.Split(strings.TrimRight(printed.String(), "\n"), "\n"); len(lines) != 1 {
				t.Errorf("printed %d lines; want the one envelope and nothing for the successful step", len(lines))
			}
			var env map[string]any
			if err := json.Unmarshal(printed.Bytes(), &env); err != nil {
				t.Fatalf("decode envelope: %v", err)
			}
			loop := loopOf(t, env)
			detail, _ := loop["detail"].(string)
			lines := strings.Split(detail, "\n")
			if len(lines) > detailLineBudget || len(detail) > detailByteBudget {
				t.Errorf("detail has %d lines and %d bytes; want at most %d and %d", len(lines), len(detail), detailLineBudget, detailByteBudget)
			}
			if lines[0] != "error: boom" || lines[len(lines)-1] != "[detail truncated]" || !strings.Contains(detail, "msg=warn-0") {
				t.Errorf("detail = %q; want the error first, a WARN line and the truncation marker last", detail)
			}

			if err := os.Remove(olderFile); err != nil {
				t.Fatalf("remove the original trace: %v", err)
			}
			copyPath, _ := loop["trace_copy"].(string)
			copied, err := os.ReadFile(copyPath)
			if err != nil || !strings.Contains(string(copied), fmt.Sprintf("msg=warn-%d", tt.lines-1)) || !strings.Contains(string(copied), "last-error") {
				t.Errorf("trace copy %q = %v, %v; want both trace files in order, surviving the removed original", copyPath, string(copied), err)
			}
		})
	}
}

func TestLoop_RefusalsBeforeAnyStep(t *testing.T) {
	tiergate.Require(t, 0)
	busyErr := fmt.Errorf("%w: run lock held", shedengine.ErrShedBusy)
	tests := []struct {
		name      string
		unarm     bool
		loopID    string
		wantError string
		wantKind  any
		// args, when set, replaces the detached loop's command line.
		args []string
		// noHook leaves Hooks.ConsumeAttempt nil; otherwise a row with args installs a hook returning consumeErr.
		noHook     bool
		consumeErr error
		// wantHookCalls is how many times the hook may have been called; a row without args never installs one.
		wantHookCalls int
		wantAttempt   bool
	}{
		{name: "unarmed spec", unarm: true, loopID: detachedLoopID, wantError: "arms no loop; way forward: run the step without --until-stop", wantKind: KindBootstrap},
		{name: "unusable loop id", loopID: "../escape", wantError: "way forward: run the step with --until-stop alone", wantKind: nil},
		{name: "attempt flag without until-stop", args: []string{"--" + ArbiterAttemptFlag, "3"}, wantError: "way forward: run the step with --until-stop --arbiter-attempt 3", wantKind: KindBootstrap, wantAttempt: true},
		{name: "attempt flag on a recipe consuming none", args: []string{"--" + UntilStopFlag, "--" + ArbiterAttemptFlag, "3"}, noHook: true, wantError: "this recipe consumes no arbiter attempt", wantKind: KindBootstrap, wantAttempt: true},
		{name: "attempt hook busy", args: []string{"--" + UntilStopFlag, "--" + ArbiterAttemptFlag, "3"}, consumeErr: busyErr, wantHookCalls: 1, wantError: "run lock held", wantKind: KindBusy, wantAttempt: true},
		{name: "attempt hook refuses", args: []string{"--" + UntilStopFlag, "--" + ArbiterAttemptFlag, "3"}, consumeErr: errors.New("attempt already applied"), wantHookCalls: 1, wantError: "attempt already applied", wantKind: KindBootstrap, wantAttempt: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newLoopFixture(t, continuing("B", 1))
			fx.setStatus("A", shedengine.StateBlocked, 0)
			fx.spec.Caller = "orch"
			if tt.unarm {
				fx.spec.Loop = LoopSpec{}
			}
			startCalls := 0
			fx.spec.Loop.OnStart = func() { startCalls++ }
			hookCalls := 0
			if tt.args != nil && !tt.noHook {
				fx.spec.StepBusyKind = KindBusy
				fx.spec.Hooks.ConsumeAttempt = func(_ context.Context, attempt string) error {
					hookCalls++
					if attempt != "3" {
						t.Errorf("ConsumeAttempt attempt = %q; want the flag's value 3", attempt)
					}
					return tt.consumeErr
				}
			}
			args := tt.args
			if args == nil {
				args = detachedArgs(tt.loopID)
			}

			env, code := execEnvelope(t, stepCmd(stepTexts(), fx.spec), args)

			if code != 1 || env["kind"] != tt.wantKind || !strings.Contains(fmt.Sprint(env["error"]), tt.wantError) {
				t.Errorf("exit/kind/error = %d/%v/%v; want a refusal of kind %v naming %q", code, env["kind"], env["error"], tt.wantKind, tt.wantError)
			}
			if _, present := env["loop"]; present || len(fx.requests) != 0 {
				t.Errorf("envelope %v and %d children; want no loop object and no child, since the refusal ran no loop", env, len(fx.requests))
			}
			if startCalls != 0 {
				t.Errorf("OnStart ran %d times; want never, since a refused loop runs no step", startCalls)
			}
			if hookCalls != tt.wantHookCalls {
				t.Errorf("ConsumeAttempt called %d times; want %d", hookCalls, tt.wantHookCalls)
			}
			if _, present := env["arbiter_attempt"]; present != tt.wantAttempt || (tt.wantAttempt && env["arbiter_attempt"] != "3") {
				t.Errorf("arbiter_attempt = %v (present %v); want 3 present %v", env["arbiter_attempt"], present, tt.wantAttempt)
			}
			if pending := fx.readStatus().PendingBy; pending != "" {
				t.Errorf("PendingBy = %q; want empty, since a refused waiter records no label", pending)
			}
		})
	}
}

// TestLoop_ArbiterAttemptConsumedByTheWaiter pins the one path no refusal covers: a ConsumeAttempt returning nil runs once with the flag's value before the loop is spawned or any child started, and neither the loop nor its children carry the attempt.
// The loop and its children do carry the armed child flags.
func TestLoop_ArbiterAttemptConsumedByTheWaiter(t *testing.T) {
	tiergate.Require(t, 0)
	w := newWaitWorld(t, halting(shedengine.StateAwaiting, "", 1))
	w.setStatus("A", shedengine.StateBlocked, 0)
	w.spec.Caller = "orch"
	w.spec.Loop.ChildFlags = []string{"--full"}
	var consumed []string
	var spawnedBeforeHook, childrenBeforeHook int
	w.spec.Hooks.ConsumeAttempt = func(_ context.Context, attempt string) error {
		consumed = append(consumed, attempt)
		spawnedBeforeHook = len(w.spawnedIDs())
		childrenBeforeHook = len(w.requests)
		return nil
	}
	var loopArgv []string
	var pendingAtSpawn string
	w.spec.Loop.Spawn = func(argv []string) (<-chan struct{}, error) {
		loopArgv = argv
		pendingAtSpawn = w.readStatus().PendingBy
		return w.spawnDetached(argv)
	}

	var printed bytes.Buffer
	code := clihelp.Execute(stepCmd(stepTexts(), w.spec), &printed, []string{"--" + UntilStopFlag, "--" + ArbiterAttemptFlag, "3"})
	if pendingAtSpawn != "orch" {
		t.Errorf("PendingBy at spawn time = %q; want orch, recorded by the waiter before any loop or child starts", pendingAtSpawn)
	}

	if code != 0 || !strings.Contains(printed.String(), `"stop":"halted"`) {
		t.Fatalf("exit %d, output %q; want the loop to run to its halted stop", code, printed.String())
	}
	if !reflect.DeepEqual(consumed, []string{"3"}) || spawnedBeforeHook != 0 || childrenBeforeHook != 0 {
		t.Errorf("ConsumeAttempt calls %v, %d loops and %d children before it; want one call with 3 and nothing started yet", consumed, spawnedBeforeHook, childrenBeforeHook)
	}
	for _, argv := range append([][]string{loopArgv}, childArgvs(w.requests)...) {
		if slices.ContainsFunc(argv, func(arg string) bool { return strings.Contains(arg, ArbiterAttemptFlag) }) {
			t.Errorf("argv %v carries the arbiter attempt; want it dropped", argv)
		}
		if !slices.Contains(argv, "--full") {
			t.Errorf("argv %v lacks the armed child flag --full", argv)
		}
	}

	t.Run("UndecodableStatusStillSpawnsTheLoop", func(t *testing.T) {
		w := newWaitWorld(t, halting(shedengine.StateAwaiting, "", 1))
		w.spec.Caller = "orch"
		if err := os.WriteFile(w.paths.StatusPath, []byte("{"), 0o644); err != nil {
			t.Fatalf("corrupt status: %v", err)
		}
		spawns := 0
		w.spec.Loop.Spawn = func(argv []string) (<-chan struct{}, error) {
			spawns++
			return w.spawnDetached(argv)
		}

		clihelp.Execute(stepCmd(stepTexts(), w.spec), &bytes.Buffer{}, []string{"--" + UntilStopFlag})
		if spawns != 1 {
			t.Errorf("loop spawned %d times; want 1, since a label that cannot be recorded never stops the loop", spawns)
		}
	})
}

// childArgvs lists the command line of each request.
func childArgvs(requests []ChildRequest) [][]string {
	var argvs [][]string
	for _, req := range requests {
		argvs = append(argvs, req.Argv)
	}
	return argvs
}

// fakeClock is a clock whose Sleep advances it at once, so a watch of minutes runs in no time.
// Sleep advances the awake reading with wall time, and asleep moves wall time alone, the way a machine suspend does.
// onAdvance, when set, runs after each advance with the time elapsed since the clock's start.
type fakeClock struct {
	mu        sync.Mutex
	start     time.Time
	now       time.Time
	awake     time.Duration
	sleeps    int
	onAdvance func(elapsed time.Duration)
}

func newFakeClock() *fakeClock {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &fakeClock{start: start, now: start}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.now = c.now.Add(delay)
	c.awake += delay
	c.sleeps++
	elapsed := c.now.Sub(c.start)
	hook := c.onAdvance
	c.mu.Unlock()
	if hook != nil {
		hook(elapsed)
	}
	return ctx.Err()
}

// Awake is the awake-clock reading, which a sleep does not advance.
func (c *fakeClock) Awake() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.awake
}

// asleep moves wall time by d alone.
func (c *fakeClock) asleep(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *fakeClock) sleepCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sleeps
}

// hangingChild is a child step that never exits until it is released by Kill, by Quit when exitOnQuit is set, or by the test.
type hangingChild struct {
	exitOnQuit bool
	mu         sync.Mutex
	calls      []string
	exit       chan struct{}
	once       sync.Once
}

func newHangingChild(exitOnQuit bool) *hangingChild {
	return &hangingChild{exitOnQuit: exitOnQuit, exit: make(chan struct{})}
}

func (c *hangingChild) release() { c.once.Do(func() { close(c.exit) }) }

func (c *hangingChild) record(call string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, call)
}

func (c *hangingChild) Wait() error {
	<-c.exit
	return errors.New("signal: killed")
}

func (c *hangingChild) Quit() error {
	c.record("quit")
	if c.exitOnQuit {
		c.release()
	}
	return nil
}

func (c *hangingChild) Kill() error {
	c.record("kill")
	c.release()
	return nil
}

func (c *hangingChild) Record() proc.TreeRecord { return proc.TreeRecord{PID: 4242, PGID: 4242} }

func (c *hangingChild) recorded() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.calls...)
}

func TestLoop_WatchdogKillsAnIdleChild(t *testing.T) {
	tiergate.Require(t, 0)
	const window = 10 * time.Minute
	tests := []struct {
		name        string
		idleTimeout time.Duration
		exitOnQuit  bool
		// activity, when set, is the activity reading: it answers the clock's time until elapsed passes the window twice over, when the child finishes its step on its own.
		activity bool
		// quiet is a child that exits at once with a record, under a watchdog that is disarmed.
		quiet bool
		// sleep is a machine sleep of that length, taken once two minutes have elapsed.
		sleep time.Duration
		// pausedFor is how long a live pause entry covers the run from the clock's start; with resumed set the entry is resumed then, otherwise it lasts until the script halts the child.
		pausedFor time.Duration
		resumed   bool
		// haltAfter is the elapsed time after which the script lets the child finish its step on its own.
		haltAfter time.Duration
		// wantElapsed, when set, is the time the clock has run when the loop ends, the kill's quit grace included.
		wantElapsed time.Duration
		wantStop    LoopStop
		wantCalls   []string
		wantIdle    string
	}{
		{name: "an idle child is quit, then killed", idleTimeout: window, wantStop: LoopStopInterrupted, wantCalls: []string{"quit", "kill"}, wantIdle: "10m0s"},
		{name: "a child that exits within the grace after quit is still reported watchdog", idleTimeout: window, exitOnQuit: true, wantStop: LoopStopInterrupted, wantCalls: []string{"quit", "kill"}, wantIdle: "10m0s"},
		{name: "a window below the floor is raised to a minute", idleTimeout: 10 * time.Second, wantStop: LoopStopInterrupted, wantCalls: []string{"quit", "kill"}, wantIdle: "1m0s"},
		{name: "advancing agent activity keeps the child alive past the window", idleTimeout: window, activity: true, wantStop: LoopStopHalted},
		{name: "a zero window never kills", quiet: true, wantStop: LoopStopHalted},
		{name: "a three-hour sleep does not count as idle time", idleTimeout: window, sleep: 3 * time.Hour, wantElapsed: 3*time.Hour + window + quitGrace, wantStop: LoopStopInterrupted, wantCalls: []string{"quit", "kill"}, wantIdle: "10m0s"},
		{name: "a child covered by a pause past its window is never killed", idleTimeout: window, pausedFor: window + 2*time.Hour, haltAfter: window + 2*time.Hour, wantStop: LoopStopHalted},
		{name: "a resumed pause counts no idle time until the resume", idleTimeout: window, pausedFor: time.Hour, resumed: true, wantElapsed: time.Hour + window + quitGrace, wantStop: LoopStopInterrupted, wantCalls: []string{"quit", "kill"}, wantIdle: "10m0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newLoopFixture(t)
			clock := newFakeClock()
			child := newHangingChild(tt.exitOnQuit)
			fx.spec.Loop.IdleTimeout = tt.idleTimeout
			fx.spec.Loop.Now = clock.Now
			fx.spec.Loop.Sleep = clock.Sleep
			fx.spec.Loop.Awake = clock.Awake
			var kills []WatchdogKill
			fx.spec.Loop.OnWatchdogKill = func(kill WatchdogKill) string {
				kills = append(kills, kill)
				return "stopped runs"
			}
			var orphaned []string
			fx.spec.Loop.OnStepOrphaned = func(traceID string) string {
				orphaned = append(orphaned, traceID)
				return "orphaned note"
			}
			fx.spec.Loop.Runner = func(_ context.Context, req ChildRequest) (Child, error) {
				fx.mu.Lock()
				fx.requests = append(fx.requests, req)
				fx.mu.Unlock()
				if tt.quiet {
					return fakeChild{waitErr: halting(shedengine.StateDone, "", 1)(fx, traceIDOf(req), req)}, nil
				}
				return child, nil
			}
			haltAfter := tt.haltAfter
			if tt.activity {
				fx.spec.Loop.Activity = func() (time.Time, bool, error) { return clock.Now(), true, nil }
				haltAfter = 2 * window
			}
			slept := false
			clock.onAdvance = func(elapsed time.Duration) {
				if tt.sleep > 0 && !slept && elapsed > 2*time.Minute {
					slept = true
					clock.asleep(tt.sleep)
				}
				if haltAfter > 0 && elapsed > haltAfter {
					_ = halting(shedengine.StateDone, "", 1)(fx, traceIDOf(fx.requests[0]), fx.requests[0])
					child.release()
				}
			}
			if tt.pausedFor > 0 {
				pauseEnd := clock.start.Add(tt.pausedFor)
				fx.spec.Loop.Pause = func(now time.Time) (pauserecord.Coverage, error) {
					if tt.resumed && !now.Before(pauseEnd) {
						return pauserecord.Coverage{Intervals: []pauserecord.Interval{{Start: clock.start, End: pauseEnd}}}, nil
					}
					entry := pauserecord.Entry{PausedAt: clock.start}
					return pauserecord.Coverage{Covered: true, Entry: entry, Intervals: []pauserecord.Interval{{Start: clock.start, End: now}}}, nil
				}
			}

			env, code := fx.execute()

			loop := loopOf(t, env)
			if loop["stop"] != string(tt.wantStop) {
				t.Fatalf("loop stop = %v; want %s (%v)", loop["stop"], tt.wantStop, env)
			}
			if got := child.recorded(); !reflect.DeepEqual(got, tt.wantCalls) {
				t.Errorf("child calls = %v; want %v", got, tt.wantCalls)
			}
			if tt.wantStop != LoopStopInterrupted && len(kills) != 0 {
				t.Errorf("OnWatchdogKill calls = %+v; want none for a child the watchdog did not kill", kills)
			}
			if len(orphaned) != 0 {
				t.Errorf("OnStepOrphaned calls = %v; want none, since the watchdog or no kill left a record or a kill note", orphaned)
			}
			if tt.quiet && clock.sleepCount() != 0 {
				t.Errorf("clock slept %d times; want none under a disarmed watchdog", clock.sleepCount())
			}
			if elapsed := clock.Now().Sub(clock.start); tt.wantElapsed > 0 && elapsed != tt.wantElapsed {
				t.Errorf("clock ran %s; want %s", elapsed, tt.wantElapsed)
			}
			if tt.wantStop != LoopStopInterrupted {
				return
			}

			wantCause := fmt.Sprintf("watchdog: the step watchdog killed the step after %s of awake idle time (window %s, last activity %s); stopped runs",
				tt.wantIdle, max(tt.idleTimeout, time.Minute), clock.start.Format(time.RFC3339))
			if len(kills) != 1 || kills[0].TraceID != fx.childIDs()[0] || kills[0].Window != max(tt.idleTimeout, time.Minute) || kills[0].Idle.String() != tt.wantIdle || !kills[0].LastActivity.Equal(clock.start) {
				t.Errorf("OnWatchdogKill calls = %+v; want one with the child's trace id, the window, idle %s and the clock's start as last activity", kills, tt.wantIdle)
			}
			wantText := "shedverbs: step A interrupted (" + wantCause + "); way forward: read loop.trace_copy and loop.stderr_path, apply the interrupted rule under loop.interrupt_policy, then re-run lym shed step run-1 --until-stop"
			_, wantStderr := fx.spec.Loop.StopFiles(fx.childIDs()[0])
			if code != 1 || env["kind"] != KindInterrupted || env["error"] != wantText {
				t.Errorf("exit/kind/error = %d/%v/%v; want the interrupted watchdog stop %q", code, env["kind"], env["error"], wantText)
			}
			if loop["interrupt_policy"] != "policy-A" || loop["stderr_path"] != wantStderr || loop["state"] != "failed" {
				t.Errorf("loop interrupt_policy/stderr_path/state = %v/%v/%v; want policy-A/%s/failed", loop["interrupt_policy"], loop["stderr_path"], loop["state"], wantStderr)
			}
			if detail, _ := loop["detail"].(string); !strings.Contains(detail, "watchdog") || !strings.Contains(detail, "for "+tt.wantIdle+" ") {
				t.Errorf("loop detail = %q; want it naming the watchdog and the idle time %s", detail, tt.wantIdle)
			}
			if st := fx.readStatus(); st.State != shedengine.StateFailed || st.Error != wantText {
				t.Errorf("status state/error = %s/%q; want failed with the stop's text", st.State, st.Error)
			}
		})
	}
}

func TestLoop_ExitHookRunsOnceAtEveryStop(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		script    childScript
		wantStop  LoopStop
		wantState shedengine.State
	}{
		{name: "halted", script: halting(shedengine.StateBlocked, "stuck", 1), wantStop: LoopStopHalted, wantState: shedengine.StateBlocked},
		{name: "error", script: failing(KindProducer, "", "boom"), wantStop: LoopStopError, wantState: shedengine.StateFailed},
		{name: "interrupted", script: func(*loopFixture, string, ChildRequest) error { return errors.New("exit status 3") }, wantStop: LoopStopInterrupted, wantState: shedengine.StateFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newLoopFixture(t, tt.script)
			var stops []LoopStop
			var statuses []shedengine.Status
			fx.spec.Loop.OnExit = func(stop LoopStop, st shedengine.Status) {
				stops = append(stops, stop)
				statuses = append(statuses, st)
			}

			env, _ := fx.execute()

			if !reflect.DeepEqual(stops, []LoopStop{tt.wantStop}) {
				t.Fatalf("OnExit stops = %v; want exactly [%s]", stops, tt.wantStop)
			}
			if got := statuses[0]; got.State != tt.wantState || !reflect.DeepEqual(got, fx.readStatus()) {
				t.Errorf("OnExit status = %+v; want the final status file %+v in state %s", got, fx.readStatus(), tt.wantState)
			}
			if loopOf(t, env)["stop"] != string(tt.wantStop) {
				t.Errorf("envelope loop stop = %v; want %s, written after the hook", loopOf(t, env)["stop"], tt.wantStop)
			}
		})
	}
}

func TestLoop_TerminatingSignalIsMarkedInTheLoopLog(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		endedBy func() (LoopEnder, bool)
		// late delivers the signal only once the step child has ended and the loop has asked who ended it.
		late bool
		// wantSender is the mark's clause between the signal and the end of the mark.
		wantSender string
	}{
		{
			name:       "NoLymEnd_NamesASenderOutsideLym",
			wantSender: " from a sender outside lym's ends of the run's processes, as the host, the operator or a stray kill,",
		},
		{
			name:       "LymEndNamesNoSender_NamesASenderOutsideLym",
			endedBy:    func() (LoopEnder, bool) { return LoopEnder{}, false },
			wantSender: " from a sender outside lym's ends of the run's processes, as the host, the operator or a stray kill,",
		},
		{
			name:       "LymEnd_NamesTheEndingProcess",
			endedBy:    func() (LoopEnder, bool) { return LoopEnder{By: "process 77 (lym batten cancel run-1)"}, true },
			wantSender: " from lym's end of the run's processes by process 77 (lym batten cancel run-1)",
		},
		{
			name:       "LymEndTheNextDriverResumes_SaysSoAndNamesTheEndingProcess",
			endedBy:    func() (LoopEnder, bool) { return LoopEnder{By: "process 78 (lym beam stop)", Resumes: true}, true },
			wantSender: " from lym's end of the run's processes for its next driver to resume, by process 78 (lym beam stop)",
		},
		{
			name:       "LymEndSignalDeliveredAfterTheStepChildEnded_LeavesNoEnvelope",
			endedBy:    func() (LoopEnder, bool) { return LoopEnder{By: "process 77 (lym batten cancel run-1)"}, true },
			late:       true,
			wantSender: " from lym's end of the run's processes by process 77 (lym batten cancel run-1)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			received := make(chan os.Signal, 1)
			raised := make(chan os.Signal, 1)
			var raisedSignal os.Signal
			fx := newLoopFixture(t, func(fx *loopFixture, traceID string, req ChildRequest) error {
				if tt.late {
					return errors.New("signal: terminated")
				}
				received <- syscall.SIGTERM
				raisedSignal = <-raised
				return halting(shedengine.StateDone, "", 1)(fx, traceID, req)
			})
			fx.spec.Loop.Signals = func() (<-chan os.Signal, func()) { return received, func() {} }
			fx.spec.Loop.Raise = func(sig os.Signal) { raised <- sig }
			fx.spec.Loop.EndedBy = tt.endedBy
			if tt.late {
				var deliver sync.Once
				fx.spec.Loop.EndedBy = func() (LoopEnder, bool) {
					deliver.Do(func() { received <- syscall.SIGTERM })
					return tt.endedBy()
				}
			}

			var out bytes.Buffer
			clihelp.Execute(stepCmd(stepTexts(), fx.spec), &out, detachedArgs(detachedLoopID))

			if tt.late {
				select {
				case raisedSignal = <-raised:
				default:
				}
			}
			if raisedSignal != syscall.SIGTERM {
				t.Errorf("raised signal = %v; want SIGTERM, raised once the loop recorded it", raisedSignal)
			}
			if _, found := readLoopEnvelopeFile(fx.spec.Loop.EnvelopePath); found || out.Len() != 0 || !fileExists(fx.spec.Loop.PIDPath) {
				t.Errorf("envelope found %v, output %q, pid file present %v; want no envelope and the dead loop's pid file left for the waiter", found, out.String(), fileExists(fx.spec.Loop.PIDPath))
			}
			log, err := os.ReadFile(fx.spec.Loop.LogPath)
			if want := "lym shed: loop " + detachedLoopID + " received signal terminated" + tt.wantSender + " and ends without an envelope\n"; err != nil || string(log) != want {
				t.Errorf("loop log = %q, %v; want the signal's mark %q", log, err, want)
			}
		})
	}
}

// TestLoop_EndWithoutAnEnvelopeIsMarkedInTheLoopLog pins the loop-log mark of a loop's own end.
// The loop ends without an envelope for a reason of its own.
// It also pins that the loop returns its exit code, and that the pid file a loop leaves records the boot it started in.
func TestLoop_EndWithoutAnEnvelopeIsMarkedInTheLoopLog(t *testing.T) {
	tiergate.Require(t, 0)
	const loopBootID = "boot-a"
	tests := []struct {
		name string
		// arrange readies the fixture so the loop ends without an envelope.
		arrange  func(t *testing.T, fx *loopFixture)
		wantMark string
		wantCode int
		// wantBootID is whether the pid file left behind is the loop's own, recording loopBootID.
		wantBootID bool
	}{
		{
			name: "a dead loop's pid file refuses the step",
			arrange: func(t *testing.T, fx *loopFixture) {
				if err := WriteLoopPIDRecord(fx.spec.Loop.PIDPath, LoopPIDRecord{LoopID: "dead-0"}); err != nil {
					t.Fatalf("write the dead loop's pid file: %v", err)
				}
			},
			wantMark: "ends without an envelope: refuses to step: the pid file records a loop that ended without an envelope",
			wantCode: 1,
		},
		{
			name: "an envelope path the loop cannot write",
			arrange: func(t *testing.T, fx *loopFixture) {
				if err := os.MkdirAll(fx.spec.Loop.EnvelopePath, 0o755); err != nil {
					t.Fatalf("block the envelope path with a directory: %v", err)
				}
			},
			wantMark:   "could not write its envelope: ",
			wantCode:   0,
			wantBootID: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newLoopFixture(t, halting(shedengine.StateDone, "", 1))
			fx.spec.Loop.BootID = func() (string, bool) { return loopBootID, true }
			tt.arrange(t, fx)

			var out bytes.Buffer
			if got := clihelp.Execute(stepCmd(stepTexts(), fx.spec), &out, detachedArgs(detachedLoopID)); got != tt.wantCode {
				t.Errorf("step exit code = %d; want %d", got, tt.wantCode)
			}

			log, err := os.ReadFile(fx.spec.Loop.LogPath)
			if want := loopLogMarkPrefix + detachedLoopID + " " + tt.wantMark; err != nil || !strings.Contains(string(log), want) {
				t.Errorf("loop log = %q, %v; want the mark %q", log, err, want)
			}
			if !tt.wantBootID {
				return
			}
			if rec, found, err := ReadLoopPIDRecord(fx.spec.Loop.PIDPath); err != nil || !found || rec.BootID != loopBootID {
				t.Errorf("pid record = %+v, found %v, %v; want the loop's record with boot id %q", rec, found, err, loopBootID)
			}
		})
	}
}

func TestLoop_ChildStdoutIsMarkedInTheLoopLog(t *testing.T) {
	tiergate.Require(t, 0)
	const ownOutput = "the loop's own output"
	tests := []struct {
		name   string
		stdout string
		// want builds the expected log from the child's trace id.
		want func(traceID string) string
	}{
		{"LinesArePrefixedAndOpenALineOfTheirOwn", "first\nsecond", func(id string) string {
			return ownOutput + "\nlym shed: step " + id + " output: first\nlym shed: step " + id + " output: second\n"
		}},
		{"TrailingNewlineAddsNoEmptyLine", "first\n", func(id string) string {
			return ownOutput + "\nlym shed: step " + id + " output: first\n"
		}},
		{"EmptyOutputKeepsNothing", "", func(string) string { return ownOutput }},
		{"LoneNewlineKeepsNothing", "\n", func(string) string { return ownOutput }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tiergate.Require(t, 0)
			var traceID string
			fx := newLoopFixture(t, func(fx *loopFixture, id string, req ChildRequest) error {
				traceID = id
				_, _ = req.Stdout.Write([]byte(tt.stdout))
				return halting(shedengine.StateDone, "", 1)(fx, id, req)
			})
			if err := os.MkdirAll(fx.stepsDir, 0o755); err != nil {
				t.Fatalf("create the steps directory: %v", err)
			}
			// The loop's own output ends without a newline, so the child's first line must open a line of its own.
			if err := os.WriteFile(fx.spec.Loop.LogPath, []byte(ownOutput), 0o644); err != nil {
				t.Fatalf("write the loop log: %v", err)
			}

			fx.execute()

			log, err := os.ReadFile(fx.spec.Loop.LogPath)
			if want := tt.want(traceID); err != nil || string(log) != want {
				t.Errorf("loop log = %q, %v; want %q", log, err, want)
			}
		})
	}
}

func TestLoop_WakeHookRunsOnWatchWakes(t *testing.T) {
	tiergate.Require(t, 0)
	const wakesBeforeExit = 4
	fx := newLoopFixture(t)
	clock := newFakeClock()
	child := newHangingChild(false)
	var mu sync.Mutex
	var delays []time.Duration
	wakes := 0
	fx.spec.Loop.Now = clock.Now
	fx.spec.Loop.Sleep = func(ctx context.Context, delay time.Duration) error {
		mu.Lock()
		delays = append(delays, delay)
		mu.Unlock()
		return clock.Sleep(ctx, delay)
	}
	fx.spec.Loop.OnWake = func() {
		mu.Lock()
		defer mu.Unlock()
		wakes++
	}
	fx.spec.Loop.Runner = func(_ context.Context, req ChildRequest) (Child, error) {
		fx.mu.Lock()
		fx.requests = append(fx.requests, req)
		fx.mu.Unlock()
		return child, nil
	}
	clock.onAdvance = func(time.Duration) {
		mu.Lock()
		reached := len(delays) == wakesBeforeExit
		mu.Unlock()
		if reached {
			_ = halting(shedengine.StateDone, "", 1)(fx, traceIDOf(fx.requests[0]), fx.requests[0])
			child.release()
		}
	}

	env, _ := fx.execute()

	if loopOf(t, env)["stop"] != string(LoopStopHalted) {
		t.Fatalf("loop stop = %v; want halted (%v)", loopOf(t, env)["stop"], env)
	}
	if calls := child.recorded(); len(calls) != 0 {
		t.Errorf("child calls = %v; want none, since a disarmed watchdog never kills", calls)
	}
	wantPrefix := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	if len(delays) < wakesBeforeExit || !reflect.DeepEqual(delays[:wakesBeforeExit], wantPrefix) {
		t.Errorf("watch delays = %v; want them to start %v, doubling from a second", delays, wantPrefix)
	}
	if wakes != len(delays) {
		t.Errorf("hook ran %d times for %d watch wakes; want one run per wake", wakes, len(delays))
	}
}

// TestStderrExcerpt pins the stderr lines an interrupted cause carries when the child wrote no Go crash: the last non-empty lines, or none for an absent file.
// A Go crash's lines are pinned by the interrupted-child test.
func TestStderrExcerpt(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	tail := filepath.Join(dir, "tail.log")
	if err := os.WriteFile(tail, []byte("one\ntwo\n\nthree\nfour\n\n"), 0o644); err != nil {
		t.Fatalf("write stderr: %v", err)
	}
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "LastLines", path: tail, want: "two | three | four"},
		{name: "AbsentFile", path: filepath.Join(dir, "absent.log"), want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stderrExcerpt(tt.path); got != tt.want {
				t.Errorf("stderrExcerpt(%s) = %q; want %q", tt.path, got, tt.want)
			}
		})
	}
}
