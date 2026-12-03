// enginedispatch_test.go covers how a Runner picks each run's engine from its EngineSet.
// Start and Open resolve the spec's engine and record it;
// every later operation resolves the engine the run's record names.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// dispatchEngine is a fakeEngine that records every seam method consulted, per instance.
// It answers with values that differ by instance name: its own interrupt key, settle and session commands.
// It carries every optional capability a dispatch row consults.
type dispatchEngine struct {
	*fakeEngine

	name   string
	callMu sync.Mutex
	calls  []string
}

func newDispatchEngine(name string, settle time.Duration) *dispatchEngine {
	return &dispatchEngine{fakeEngine: &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd-" + name}, Settle: settle}, name: name}
}

func (e *dispatchEngine) record(method string) {
	e.callMu.Lock()
	defer e.callMu.Unlock()
	e.calls = append(e.calls, method)
}

func (e *dispatchEngine) consulted() []string {
	e.callMu.Lock()
	defer e.callMu.Unlock()
	return slices.Clone(e.calls)
}

func (e *dispatchEngine) forget() {
	e.callMu.Lock()
	defer e.callMu.Unlock()
	e.calls = nil
}

func (e *dispatchEngine) Prepare(runDir string, spec Spec, cfg Config) (Launch, error) {
	e.record("Prepare")
	return e.fakeEngine.Prepare(runDir, spec, cfg)
}

func (e *dispatchEngine) ParseEvents(data []byte) ([]Event, error) {
	e.record("ParseEvents")
	return e.fakeEngine.ParseEvents(data)
}

func (e *dispatchEngine) Startup(capture string) StartupState {
	e.record("Startup")
	return e.fakeEngine.Startup(capture)
}

func (e *dispatchEngine) InterruptSequence() []PaneInput {
	e.record("InterruptSequence")
	return []PaneInput{{Key: "Interrupt-" + e.name}}
}

func (e *dispatchEngine) RunningTurn(capture string) bool {
	e.record("RunningTurn")
	return e.fakeEngine.RunningTurn(capture)
}

func (e *dispatchEngine) InterruptSettle() time.Duration {
	e.record("InterruptSettle")
	return e.fakeEngine.InterruptSettle()
}

func (e *dispatchEngine) ColorSequence(color segmentcolor.Color) []PaneInput {
	e.record("ColorSequence")
	return []PaneInput{{Text: "/color-" + e.name + " " + string(color), Submit: true}}
}

func (e *dispatchEngine) ContextTokens(Event) ContextReading {
	e.record("ContextTokens")
	return ContextReading{Tokens: len(e.name), Known: true}
}

func (e *dispatchEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	e.record("CompactedSince")
	return CompactionBoundary{}, false
}

func (e *dispatchEngine) IdleSession(string) bool {
	e.record("IdleSession")
	return true
}

func (e *dispatchEngine) PaneTooShort(string) bool {
	e.record("PaneTooShort")
	return false
}

func (e *dispatchEngine) ClearSessionSequence() []PaneInput {
	e.record("ClearSessionSequence")
	return []PaneInput{{Text: "/clear-" + e.name, Submit: true}}
}

func (e *dispatchEngine) CompactSessionSequence(focus string) []PaneInput {
	e.record("CompactSessionSequence")
	return []PaneInput{{Text: "/compact-" + e.name + " " + focus, Submit: true}}
}

func (e *dispatchEngine) ReloadPluginsSequence() []PaneInput {
	e.record("ReloadPluginsSequence")
	return []PaneInput{{Text: "/reload-" + e.name, Submit: true}}
}

func (e *dispatchEngine) RemoteControlSequence(name string) []PaneInput {
	e.record("RemoteControlSequence")
	return []PaneInput{{Text: "/remote-control-" + e.name + " " + name, Submit: true}}
}

func (e *dispatchEngine) SkillLoadMessage(skills []string) string {
	e.record("SkillLoadMessage")
	return "LOAD-" + e.name + ":" + strings.Join(skills, ",")
}

func (e *dispatchEngine) ClassifySkillLoad(Event, []string) SkillLoadReport {
	e.record("ClassifySkillLoad")
	return SkillLoadReport{Verified: true}
}

func (e *dispatchEngine) DefaultSkillLoadTimeout() time.Duration {
	e.record("DefaultSkillLoadTimeout")
	return time.Second
}

func (e *dispatchEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	e.record("ParseSessionSignals")
	return nil, len(data)
}

func (e *dispatchEngine) OpenLaunch(string, OpenSpec, Config) (Launch, error) {
	e.record("OpenLaunch")
	return Launch{Cmd: "open-" + e.name, ResumeCmd: "resume-" + e.name, SessionID: "session-" + e.name}, nil
}

var (
	_ SessionCycler       = (*dispatchEngine)(nil)
	_ RemoteController    = (*dispatchEngine)(nil)
	_ SkillLoader         = (*dispatchEngine)(nil)
	_ SessionSignalParser = (*dispatchEngine)(nil)
	_ SessionOpener       = (*dispatchEngine)(nil)
	_ InterruptGuard      = (*dispatchEngine)(nil)
)

// dispatchRig is a Runner over a set of two dispatchEngines, "a" (the default) and "b", and a plain engine "p".
// The plain engine "p" carries no optional capabilities.
type dispatchRig struct {
	t       *testing.T
	fx      *fixture
	reed    *fakeReed
	a, b    *dispatchEngine
	engines EngineSet
}

func newDispatchRig(t *testing.T) *dispatchRig {
	t.Helper()
	a, b := newDispatchEngine("a", 7*time.Millisecond), newDispatchEngine("b", 9*time.Millisecond)
	engines := NewEngineSet("a", map[string]Engine{"a": a, "b": b, "p": &fakeEngine{}})
	reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, CaptureQueue: []string{"IDLE"}}
	readyStart(reed, a.fakeEngine)
	readyStart(reed, b.fakeEngine)
	fx := newFixture(t, reed, a, withEngines(engines), withConfig(fastConfig), withSeparateRunDir())
	return &dispatchRig{t: t, fx: fx, reed: reed, a: a, b: b, engines: engines}
}

// start starts a run on the named engine and forgets what the start consulted.
func (r *dispatchRig) start(engine string) *Run {
	r.t.Helper()
	run, err := r.fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{"out.md"}, ModelChoice: ModelChoice{Engine: engine}})
	if err != nil {
		r.t.Fatalf("Start(engine %q) error: %v", engine, err)
	}
	r.a.forget()
	r.b.forget()
	return run
}

// record returns the run record the Runner holds for strand-1.
func (r *dispatchRig) record() (RunState, string) {
	r.t.Helper()
	state, runDir, err := FindRun(r.fx.Runner.cfg, r.fx.Anchor, "strand-1")
	if err != nil {
		r.t.Fatalf("FindRun(strand-1): %v", err)
	}
	return state, runDir
}

// writeEvents appends one STOP line to the run's events file, so a read of the events has data to parse.
func (r *dispatchRig) writeEvents(state RunState) {
	r.t.Helper()
	if err := os.WriteFile(state.EventsPath, []byte("STOP:done\n"), 0o644); err != nil {
		r.t.Fatalf("write events: %v", err)
	}
}

// dispatchOp is one engine-consulting operation on a run of strand-1.
// wantMethod is the seam method the run's engine must record.
// wantOutcome is "ok" for a call that must succeed and "refused" for one that must fail;
// it is empty when only the consult is pinned.
type dispatchOp struct {
	name        string
	call        func(r *dispatchRig) error
	wantMethod  string
	wantOutcome string
}

func dispatchOps() []dispatchOp {
	return []dispatchOp{
		{"Runner.Send", func(r *dispatchRig) error { return r.fx.Runner.Send("strand-1", "hello") }, "IdleSession", ""},
		{"Runner.SendConditioned", func(r *dispatchRig) error {
			state, _ := r.record()
			r.writeEvents(state)
			_, err := r.fx.Runner.SendConditioned("strand-1", "hello", SendCondition{State: SessionIdleStalled})
			return err
		}, "ParseSessionSignals", ""},
		{"Runner.Interrupt", func(r *dispatchRig) error {
			r.reed.CaptureQueue = []string{"RUNNING"}
			return r.fx.Runner.Interrupt("strand-1")
		}, "InterruptSequence", ""},
		{"Runner.Inject_with_the_other_engines_interrupt_key", func(r *dispatchRig) error {
			return r.fx.Runner.Inject("strand-1", []PaneInput{{Key: "Interrupt-a"}})
		}, "InterruptSequence", "ok"},
		{"Runner.Inject_with_its_own_interrupt_key", func(r *dispatchRig) error {
			return r.fx.Runner.Inject("strand-1", []PaneInput{{Key: "Interrupt-b"}})
		}, "InterruptSequence", "refused"},
		{"Runner.PaneRunningTurn", func(r *dispatchRig) error {
			_, err := r.fx.Runner.PaneRunningTurn("strand-1")
			return err
		}, "RunningTurn", "ok"},
		{"Runner.ReadEvents", func(r *dispatchRig) error {
			state, _ := r.record()
			r.writeEvents(state)
			_, _, err := r.fx.Runner.ReadEvents("strand-1", 0)
			return err
		}, "ParseEvents", "ok"},
		{"Runner.SessionState", func(r *dispatchRig) error {
			state, _ := r.record()
			r.writeEvents(state)
			_, err := r.fx.Runner.SessionState("strand-1")
			return err
		}, "ParseSessionSignals", "ok"},
		{"Runner.SessionIdle", func(r *dispatchRig) error {
			_, err := r.fx.Runner.SessionIdle("strand-1")
			return err
		}, "IdleSession", "ok"},
		{"Runner.LoadSkills", func(r *dispatchRig) error { return r.fx.Runner.LoadSkills("strand-1", []string{"s"}) }, "SkillLoadMessage", ""},
		{"Runner.TypeColor", func(r *dispatchRig) error { return r.fx.Runner.TypeColor("strand-1", segmentcolor.Green) }, "ColorSequence", ""},
		{"Runner.ClearSession", func(r *dispatchRig) error { return r.fx.Runner.ClearSession("strand-1") }, "ClearSessionSequence", ""},
		{"Runner.TurnOnRemoteControl", func(r *dispatchRig) error {
			_, err := r.fx.Runner.TurnOnRemoteControl("strand-1", "name")
			return err
		}, "RemoteControlSequence", ""},
		{"Runner.InterruptSettle", func(r *dispatchRig) error {
			got, err := r.fx.Runner.InterruptSettle("strand-1")
			if err == nil && got != 9*time.Millisecond {
				return fmt.Errorf("InterruptSettle = %v; want the 9ms settle of engine b", got)
			}
			return err
		}, "InterruptSettle", "ok"},
		{"Runner.ContextTokens", func(r *dispatchRig) error {
			_, err := r.fx.Runner.ContextTokens("strand-1", Event{Kind: EventStop})
			return err
		}, "ContextTokens", "ok"},
		{"Runner.CompactedSince", func(r *dispatchRig) error {
			_, _, err := r.fx.Runner.CompactedSince("strand-1", Event{Kind: EventStop}, time.Time{})
			return err
		}, "CompactedSince", "ok"},
		{"Runner.ClassifySkillLoad", func(r *dispatchRig) error {
			_, err := r.fx.Runner.ClassifySkillLoad("strand-1", Event{Kind: EventStop}, []string{"s"})
			return err
		}, "ClassifySkillLoad", "ok"},
	}
}

// requireConsulted fails unless used recorded the method, and other recorded nothing.
func requireConsulted(t *testing.T, used, other *dispatchEngine, method string) {
	t.Helper()
	if !slices.Contains(used.consulted(), method) {
		t.Errorf("engine %q consulted %v; want %q among them", used.name, used.consulted(), method)
	}
	if got := other.consulted(); len(got) != 0 {
		t.Errorf("engine %q consulted %v; want nothing", other.name, got)
	}
}

// TestRunner_EngineSetDispatch pins which engine of the set each operation consults.
func TestRunner_EngineSetDispatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Start_prepares_through_the_named_engine_and_records_its_name", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			spec     string
			wantName string
		}{
			{"a", "a"},
			{"b", "b"},
			{"", "a"},
		}
		for _, tt := range tests {
			rig := newDispatchRig(t)
			used, other := rig.a, rig.b
			if tt.wantName == "b" {
				used, other = rig.b, rig.a
			}
			run, err := rig.fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{"out.md"}, ModelChoice: ModelChoice{Engine: tt.spec}})
			if err != nil {
				t.Fatalf("Start(engine %q) error: %v", tt.spec, err)
			}
			requireConsulted(t, used, other, "Prepare")
			if state, _ := rig.record(); state.Engine != tt.wantName {
				t.Errorf("Start(engine %q) recorded engine %q; want %q", tt.spec, state.Engine, tt.wantName)
			}
			if run.engineName != tt.wantName {
				t.Errorf("Start(engine %q) run engine name = %q; want %q", tt.spec, run.engineName, tt.wantName)
			}
		}
	})

	t.Run("EnginesRun_counts_a_swept_run_and_a_record_without_an_engine", func(t *testing.T) {
		t.Parallel()
		rig := newDispatchRig(t)
		if got, err := rig.fx.Runner.EnginesRun(); err != nil || len(got) != 0 {
			t.Fatalf("EnginesRun() before any run = %v, %v; want no names", got, err)
		}

		rig.start("b")
		_, runDir := rig.record()
		root := runDirRoot(rig.fx.Runner.cfg, rig.fx.Anchor)
		removed, err := sweepOrphans(root, map[string]bool{}, time.Minute, time.Now().Add(time.Hour), time.Minute, "")
		if err != nil || !slices.Equal(removed, []string{runDir}) {
			t.Fatalf("sweepOrphans() = %v, %v; want only the run dir %q removed", removed, err, runDir)
		}
		for _, name := range []string{engineLedgerFileName, engineLedgerFileName + ".lock"} {
			if _, err := os.Stat(filepath.Join(root, name)); err != nil {
				t.Errorf("%s after the orphan sweep: %v; want it kept", name, err)
			}
		}
		if got, err := rig.fx.Runner.EnginesRun(); err != nil || !slices.Equal(got, []string{"b"}) {
			t.Errorf("EnginesRun() after the run dir was swept = %v, %v; want [b]", got, err)
		}

		legacyDir := filepath.Join(runDirRoot(rig.fx.Runner.cfg, rig.fx.Anchor), "legacy")
		if err := saveRunState(legacyDir, RunState{RunID: "legacy", StrandGUID: "strand-legacy"}); err != nil {
			t.Fatalf("save legacy run record: %v", err)
		}
		if got, err := rig.fx.Runner.EnginesRun(); err != nil || !slices.Equal(got, []string{"a", "b"}) {
			t.Errorf("EnginesRun() with a record naming no engine = %v, %v; want [a b]", got, err)
		}
	})

	t.Run("Open_resolves_the_named_engine_and_refuses_one_without_a_session_opener", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			spec    string
			want    string
			wantErr bool
		}{
			{"named", "b", "b", false},
			{"default", "", "a", false},
			{"without_the_capability", "p", "", true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				rig := newDispatchRig(t)
				result, err := rig.fx.Runner.Open(OpenSpec{Role: "explore", ModelChoice: ModelChoice{Engine: tt.spec}})
				if tt.wantErr {
					if err == nil {
						t.Fatalf("Open(engine %q) = nil error; want a refusal", tt.spec)
					}
					if len(rig.reed.AddStrandCalls) != 0 {
						t.Errorf("AddStrand calls = %d; want none for a refused open", len(rig.reed.AddStrandCalls))
					}
					return
				}
				if err != nil {
					t.Fatalf("Open(engine %q) error: %v", tt.spec, err)
				}
				if result.Engine != tt.want {
					t.Errorf("Open(engine %q).Engine = %q; want %q", tt.spec, result.Engine, tt.want)
				}
				used, other := rig.a, rig.b
				if tt.want == "b" {
					used, other = rig.b, rig.a
				}
				requireConsulted(t, used, other, "OpenLaunch")
			})
		}
	})

	t.Run("an_unregistered_engine_is_refused_before_anything_is_created", func(t *testing.T) {
		t.Parallel()
		rig := newDispatchRig(t)
		_, startErr := rig.fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{"out.md"}, ModelChoice: ModelChoice{Engine: "c"}})
		_, openErr := rig.fx.Runner.Open(OpenSpec{Role: "explore", ModelChoice: ModelChoice{Engine: "c"}})
		for name, err := range map[string]error{"Start": startErr, "Open": openErr} {
			if !errors.Is(err, ErrEngineNotRegistered) || !strings.Contains(err.Error(), "a, b, p") {
				t.Errorf("%s(engine c) error = %v; want ErrEngineNotRegistered naming the registered engines", name, err)
			}
		}
		if len(rig.reed.AddStrandCalls) != 0 {
			t.Errorf("AddStrand calls = %d; want none", len(rig.reed.AddStrandCalls))
		}
		if entries, err := os.ReadDir(rig.fx.RunRoot); err != nil || len(entries) != 0 {
			t.Errorf("run root entries = %v, err = %v; want it empty", entries, err)
		}
	})

	t.Run("a_run_started_on_b_is_operated_through_b", func(t *testing.T) {
		t.Parallel()
		for _, op := range dispatchOps() {
			t.Run(op.name, func(t *testing.T) {
				t.Parallel()
				rig := newDispatchRig(t)
				rig.start("b")
				err := op.call(rig)
				switch op.wantOutcome {
				case "ok":
					if err != nil {
						t.Errorf("%s error = %v; want nil", op.name, err)
					}
				case "refused":
					if err == nil {
						t.Errorf("%s = nil error; want a refusal", op.name)
					}
				}
				requireConsulted(t, rig.b, rig.a, op.wantMethod)
			})
		}

		t.Run("Run.DeliverPendingPrompt", func(t *testing.T) {
			t.Parallel()
			rig := newDispatchRig(t)
			run := rig.start("b")
			state, runDir := rig.record()
			state.PromptLine = "pending"
			if err := saveRunState(runDir, state); err != nil {
				t.Fatalf("saveRunState: %v", err)
			}
			_, _ = run.DeliverPendingPrompt()
			if got := rig.b.consulted(); len(got) == 0 {
				t.Errorf("engine b consulted nothing; want the pending-prompt delivery to read through it")
			}
			if got := rig.a.consulted(); len(got) != 0 {
				t.Errorf("engine a consulted %v; want nothing", got)
			}
		})

		t.Run("Runner.Attach", func(t *testing.T) {
			t.Parallel()
			rig := newDispatchRig(t)
			rig.start("b")
			state, _ := rig.record()
			rig.writeEvents(state)
			seedPresentReedState(t, rig.fx.DotLym)
			out := filepath.Join(rig.fx.Worktree, "out.md")
			touchOutputFile(t, out)

			result, found, err := rig.fx.Runner.Attach(Spec{OutputFiles: []string{out}, Timeout: time.Minute})
			if err != nil || !found {
				t.Fatalf("Attach() = %+v, %v, %v; want the live run found", result, found, err)
			}
			requireConsulted(t, rig.b, rig.a, "ParseEvents")
		})
	})

	t.Run("an_attach_by_a_spec_naming_a_different_engine_waits_through_the_record_and_warns", func(t *testing.T) {
		t.Parallel()
		logs := logcapture.Capture(t)
		rig := newDispatchRig(t)
		rig.start("b")
		state, runDir := rig.record()
		rig.writeEvents(state)
		seedPresentReedState(t, rig.fx.DotLym)
		out := filepath.Join(rig.fx.Worktree, "out.md")
		touchOutputFile(t, out)
		fresh := NewRunner(rig.reed, rig.engines, rig.fx.Anchor, rig.fx.Worktree, rig.fx.Runner.cfg)
		fresh.SetClock(newFakeClock(time.Now()))

		if _, found, err := fresh.Attach(Spec{OutputFiles: []string{out}, Timeout: time.Minute, ModelChoice: ModelChoice{Engine: "a"}}); err != nil || !found {
			t.Fatalf("Attach() found = %v, error = %v; want the live run found", found, err)
		}
		requireConsulted(t, rig.b, rig.a, "ParseEvents")
		// The captured log is process-wide, so only the lines naming this run's directory belong to this attach.
		var ownLines []string
		for _, line := range strings.Split(logs.String(), "\n") {
			if strings.Contains(line, runDir) {
				ownLines = append(ownLines, line)
			}
		}
		if got := countLevelLines(strings.Join(ownLines, "\n"), "WARN", "the spec names a different engine"); got != 1 {
			t.Errorf("WARN lines naming the engine mismatch = %d; want 1; log: %s", got, logs.String())
		}
		for _, name := range []string{"specEngine=a", "recordEngine=b"} {
			if !strings.Contains(logs.String(), name) {
				t.Errorf("log lacks %q; want the Warn to name both engines; log: %s", name, logs.String())
			}
		}
	})

	t.Run("Result_carries_the_engine_the_run_was_driven_through", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			startOn    string
			clearKey   bool
			wantEngine string
		}{
			{"a_named_engine", "b", false, "b"},
			{"the_default_by_empty_name", "", false, "a"},
			{"a_record_with_no_engine_key", "b", true, "a"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				rig := newDispatchRig(t)
				rig.start(tt.startOn)
				state, runDir := rig.record()
				if tt.clearKey {
					state.Engine = ""
					if err := saveRunState(runDir, state); err != nil {
						t.Fatalf("saveRunState: %v", err)
					}
				}
				rig.writeEvents(state)
				seedPresentReedState(t, rig.fx.DotLym)
				out := filepath.Join(rig.fx.Worktree, "out.md")
				touchOutputFile(t, out)

				result, found, err := rig.fx.Runner.Attach(Spec{OutputFiles: []string{out}, Timeout: time.Minute})
				if err != nil || !found {
					t.Fatalf("Attach() = %+v, %v, %v; want the run found and driven to done", result, found, err)
				}
				if result.Outcome != OutcomeDone || result.Engine != tt.wantEngine {
					t.Errorf("Attach() Outcome, Engine = %q, %q; want %q, %q", result.Outcome, result.Engine, OutcomeDone, tt.wantEngine)
				}
			})
		}

		t.Run("a_mechanism_failure_identity", func(t *testing.T) {
			t.Parallel()
			rig := newDispatchRig(t)
			run := rig.start("b")
			state, _ := rig.record()
			if err := os.MkdirAll(state.EventsPath, 0o755); err != nil {
				t.Fatalf("make the events path unreadable: %v", err)
			}
			result, err := run.Wait()
			if err == nil {
				t.Fatalf("Wait() error = nil; want the events-file mechanism failure")
			}
			if result.Outcome != "" || result.Engine != "b" {
				t.Errorf("Wait() Outcome, Engine = %q, %q; want an empty outcome and engine b", result.Outcome, result.Engine)
			}
		})
	})

	t.Run("SessionIdle_on_a_live_strand_with_no_record_consults_the_default", func(t *testing.T) {
		t.Parallel()
		rig := newDispatchRig(t)
		rig.reed.StatusQueue = liveStrandStatus(true)
		if _, err := rig.fx.Runner.SessionIdle("strand-1"); err != nil {
			t.Fatalf("SessionIdle() error: %v", err)
		}
		requireConsulted(t, rig.a, rig.b, "IdleSession")
	})

	t.Run("Send_and_Interrupt_on_a_live_strand_with_no_record_consult_the_engine_its_provider_tag_names", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			provider   string
			call       func(rig *dispatchRig) error
			wantMethod string
			wantUsed   string
		}{
			{"Send_untagged", "", func(rig *dispatchRig) error { return rig.fx.Runner.Send("strand-1", "hello") }, "IdleSession", "a"},
			{"Send_tagged_b", "b", func(rig *dispatchRig) error { return rig.fx.Runner.Send("strand-1", "hello") }, "IdleSession", "b"},
			{"Interrupt_untagged", "", func(rig *dispatchRig) error {
				rig.reed.CaptureQueue = []string{"RUNNING"}
				return rig.fx.Runner.Interrupt("strand-1")
			}, "InterruptSequence", "a"},
			{"Interrupt_tagged_b", "b", func(rig *dispatchRig) error {
				rig.reed.CaptureQueue = []string{"RUNNING"}
				return rig.fx.Runner.Interrupt("strand-1")
			}, "InterruptSequence", "b"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				rig := newDispatchRig(t)
				rig.reed.StatusQueue = liveStrandStatus(true)
				rig.reed.StatusQueue[0].Strands[0].Provider = tt.provider
				// The fake pane never echoes the sent text, so only which engine was consulted is pinned.
				_ = tt.call(rig)
				used, other := rig.a, rig.b
				if tt.wantUsed == "b" {
					used, other = rig.b, rig.a
				}
				requireConsulted(t, used, other, tt.wantMethod)
			})
		}
	})

	t.Run("the_guid_reads_of_a_guid_with_no_run_record_fail_as_not_a_shuttle_strand", func(t *testing.T) {
		t.Parallel()
		rig := newDispatchRig(t)
		runner := rig.fx.Runner
		reads := map[string]func() error{
			"InterruptSettle": func() error { _, err := runner.InterruptSettle("nope"); return err },
			"ContextTokens":   func() error { _, err := runner.ContextTokens("nope", Event{}); return err },
			"CompactedSince": func() error {
				_, _, err := runner.CompactedSince("nope", Event{}, time.Time{})
				return err
			},
			"ClassifySkillLoad": func() error { _, err := runner.ClassifySkillLoad("nope", Event{}, nil); return err },
		}
		for name, read := range reads {
			if err := read(); err == nil || !strings.Contains(err.Error(), "is not a shuttle strand") {
				t.Errorf("%s(unknown guid) error = %v; want one saying it is not a shuttle strand", name, err)
			}
		}
	})

	t.Run("a_record_with_no_engine_key_is_driven_through_the_default", func(t *testing.T) {
		t.Parallel()
		rig := newDispatchRig(t)
		recordless := newFixture(t, rig.reed, rig.a, withEngines(rig.engines), withStrand("strand-1"))
		if err := os.WriteFile(recordless.EventsPath, []byte("STOP:done\n"), 0o644); err != nil {
			t.Fatalf("write events: %v", err)
		}
		if _, _, err := recordless.Runner.ReadEvents("strand-1", 0); err != nil {
			t.Fatalf("ReadEvents() error: %v", err)
		}
		requireConsulted(t, rig.a, rig.b, "ParseEvents")
	})

	t.Run("a_live_strand_with_no_record_is_refused_when_the_default_engine_is_unregistered", func(t *testing.T) {
		t.Parallel()
		calls := map[string]func(r *Runner) error{
			"Runner.Send":      func(r *Runner) error { return r.Send("strand-1", "hello") },
			"Runner.Interrupt": func(r *Runner) error { return r.Interrupt("strand-1") },
		}
		for name, call := range calls {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				rig := newDispatchRig(t)
				engines := NewEngineSet("missing", map[string]Engine{"a": rig.a})
				reed := &fakeReed{CaptureQueue: []string{"RUNNING"}, StatusQueue: liveStrandStatus(true)}
				fx := newFixture(t, reed, rig.a, withEngines(engines), withConfig(fastConfig), withSeparateRunDir())
				if err := call(fx.Runner); !errors.Is(err, ErrEngineNotRegistered) {
					t.Errorf("%s error = %v; want ErrEngineNotRegistered", name, err)
				}
				if len(reed.SendKeyCalls) != 0 || len(reed.SendTextCalls) != 0 || len(reed.PasteSubmitCalls) != 0 {
					t.Errorf("%s reached the pane: keys %+v, texts %+v, pastes %+v", name, reed.SendKeyCalls, reed.SendTextCalls, reed.PasteSubmitCalls)
				}
			})
		}
	})

	t.Run("a_record_naming_an_unregistered_engine_refuses_every_operation_and_never_blocks_a_stop", func(t *testing.T) {
		t.Parallel()
		tie := StepTie{StepsDir: "/steps", TraceID: "trace-c"}
		seed := func(t *testing.T) *dispatchRig {
			t.Helper()
			rig := newDispatchRig(t)
			rig.reed.StatusQueue = liveStrandStatus(true)
			runDir := filepath.Join(rig.fx.RunRoot, "run-1")
			if err := os.MkdirAll(runDir, 0o755); err != nil {
				t.Fatalf("mkdir run dir: %v", err)
			}
			state := RunState{
				RunID:       "run-1",
				StrandGUID:  "strand-1",
				StrandName:  "name-c",
				Engine:      "c",
				Outcome:     runOutcomeRunning,
				Step:        &tie,
				OutputFiles: []string{filepath.Join(rig.fx.Worktree, "out.md")},
				EventsPath:  filepath.Join(runDir, eventsFileName),
			}
			if err := saveRunState(runDir, state); err != nil {
				t.Fatalf("saveRunState: %v", err)
			}
			if err := os.WriteFile(state.EventsPath, []byte("STOP:done\n"), 0o644); err != nil {
				t.Fatalf("write events: %v", err)
			}
			return rig
		}

		for _, op := range dispatchOps() {
			t.Run(op.name, func(t *testing.T) {
				t.Parallel()
				rig := seed(t)
				if err := op.call(rig); !errors.Is(err, ErrEngineNotRegistered) {
					t.Errorf("%s error = %v; want ErrEngineNotRegistered", op.name, err)
				}
				if len(rig.reed.SendKeyCalls) != 0 || len(rig.reed.SendTextCalls) != 0 || len(rig.reed.PasteSubmitCalls) != 0 {
					t.Errorf("%s reached the pane: keys %+v, texts %+v, pastes %+v", op.name, rig.reed.SendKeyCalls, rig.reed.SendTextCalls, rig.reed.PasteSubmitCalls)
				}
			})
		}

		t.Run("Runner.Attach", func(t *testing.T) {
			t.Parallel()
			rig := seed(t)
			seedPresentReedState(t, rig.fx.DotLym)
			if _, _, err := rig.fx.Runner.Attach(Spec{OutputFiles: []string{filepath.Join(rig.fx.Worktree, "out.md")}, Timeout: time.Minute}); !errors.Is(err, ErrEngineNotRegistered) {
				t.Errorf("Attach() error = %v; want ErrEngineNotRegistered", err)
			}
		})

		stops := []struct {
			name string
			stop func(r *Runner) error
		}{
			{"StopStrand", func(r *Runner) error { return r.StopStrand("strand-1") }},
			{"StopStepRuns", func(r *Runner) error {
				report, err := r.StopStepRuns(tie)
				if err == nil && len(report.Stopped) != 1 {
					return errors.New("the step stop did not stop the run")
				}
				return err
			}},
		}
		for _, tt := range stops {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				rig := seed(t)
				if err := tt.stop(rig.fx.Runner); err != nil {
					t.Fatalf("%s error = %v; want nil, since a stop resolves no engine", tt.name, err)
				}
				if len(rig.reed.RemoveStrandCalls) != 1 || rig.reed.RemoveStrandCalls[0].GUID != "strand-1" {
					t.Errorf("RemoveStrand calls = %v; want the removal of strand-1", rig.reed.RemoveStrandCalls)
				}
			})
		}
	})
}
