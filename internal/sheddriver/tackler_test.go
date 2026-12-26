// tackler_test.go — tier 0 tests for the shed driver's tackler call,
// over a scripted agent shuttle, a fixed clock and a fake pause reader.

package sheddriver

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// agentFake is a scripted AgentShuttle: it records every call and runs the scripted hooks inside Wait and AttachIfLive, where the real agent would write its verdict.
// It is declared here and not in a test kit because a kit importing this package would be an import cycle.
type agentFake struct {
	starts       []shuttleengine.Spec
	attaches     []shuttleengine.Spec
	stoppedGUIDs []string
	// runStops counts the stops made through a started run's own handle.
	runStops int
	gates    []shuttleengine.GateSpec
	// live holds the strands a start opened and no stop has ended yet.
	live map[string]bool

	startErr   error
	runGUID    string
	onWait     func(spec shuttleengine.Spec)
	waitResult shuttleengine.Result
	waitErr    error

	attachFound  bool
	attachErr    error
	attachResult shuttleengine.Result
	onAttach     func(spec shuttleengine.Spec)

	// usageWait and usageWaitErr are the answer UsageLimitWaitWithin gives for every strand.
	usageWait    time.Duration
	usageWaitErr error
}

// UsageLimitWaitWithin answers with the scripted wait and error.
func (f *agentFake) UsageLimitWaitWithin(string, time.Time, time.Time) (time.Duration, error) {
	return f.usageWait, f.usageWaitErr
}

// EngineName names the choice's own engine, and claude for a choice naming none.
func (f *agentFake) EngineName(choice shuttleengine.ModelChoice) string {
	if choice.Engine != "" {
		return choice.Engine
	}
	return "claude"
}

// wantEngines returns the engine the fixture's settings resolve to.
// It also returns the engine whose edit directive copy a prompt must lack.
func (f *tacklerFixture) wantEngines() (engine, otherEngine string) {
	if f.settings.ModelChoice.Engine != "" {
		return f.settings.ModelChoice.Engine, "claude"
	}
	return "claude", "codex"
}

// Start records the spec and gate, opens the scripted strand and returns its run.
func (f *agentFake) Start(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (AgentRun, error) {
	if f.startErr != nil {
		return nil, f.startErr
	}
	f.starts = append(f.starts, spec)
	f.gates = append(f.gates, gate)
	if f.live == nil {
		f.live = map[string]bool{}
	}
	f.live[f.runGUID] = true
	return &agentFakeRun{fake: f, spec: spec}, nil
}

// AttachIfLive records the spec and gate, runs the onAttach hook and answers with the scripted result, found and error.
func (f *agentFake) AttachIfLive(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (shuttleengine.Result, bool, error) {
	f.attaches = append(f.attaches, spec)
	f.gates = append(f.gates, gate)
	if f.onAttach != nil {
		f.onAttach(spec)
	}
	return f.attachResult, f.attachFound, f.attachErr
}

// StopStrand records the GUID and ends that strand.
func (f *agentFake) StopStrand(guid string) error {
	f.stoppedGUIDs = append(f.stoppedGUIDs, guid)
	delete(f.live, guid)
	return nil
}

// agentFakeRun is one run a scripted shuttle started, with the spec it was started on.
type agentFakeRun struct {
	fake *agentFake
	spec shuttleengine.Spec
}

// Wait runs the onWait hook and answers with the scripted result and error, a result with no outcome reading as done.
func (r *agentFakeRun) Wait() (shuttleengine.Result, error) {
	if r.fake.onWait != nil {
		r.fake.onWait(r.spec)
	}
	result := r.fake.waitResult
	if result.Outcome == "" {
		result.Outcome = shuttleengine.OutcomeDone
	}
	return result, r.fake.waitErr
}

// Stop counts the stop and ends the run's strand.
func (r *agentFakeRun) Stop() error {
	r.fake.runStops++
	delete(r.fake.live, r.fake.runGUID)
	return nil
}

// StrandGUID returns the scripted strand GUID.
func (r *agentFakeRun) StrandGUID() string { return r.fake.runGUID }

// tacklerFixture is one temp run directory with the tackler call's seams over it.
type tacklerFixture struct {
	t    *testing.T
	root string
	now  time.Time

	status         shedengine.Status
	settings       TacklerSettings
	fake           *agentFake
	snapshot       WorktreeSnapshot
	paused         time.Duration
	pausedErr      error
	closed         func(spawned time.Time) bool
	producers      []string
	envelope       string
	reportPath     string
	gotoRoutedFrom bool
	noSnapshot     bool
	// The log paths the prompt points at, each empty for a log that does not exist.
	traceDir, driverLog, traceCopy, stderrPath string
	// gotoGuard is the told goto guard the deps carry, nil for none.
	gotoGuard shedengine.GotoGuard
	// stencilsDir, when set, is where the call reads its stencils;
	// empty reads a seeded copy.
	stencilsDir string
}

const tacklerTestRun = "operator-surface"

// newTacklerFixture returns a fixture over a new temporary directory, at a failed stop on Plan-Bouncer.
func newTacklerFixture(t *testing.T) *tacklerFixture {
	t.Helper()
	root := t.TempDir()
	return &tacklerFixture{
		t:    t,
		root: root,
		now:  time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC),
		status: shedengine.Status{
			CurrentProducer: "Plan-Bouncer",
			State:           shedengine.StateFailed,
			History: []shedengine.HistoryEntry{
				{Producer: "Plan-Draft", Outcome: shedengine.Done},
				{Producer: "Plan-Write", Outcome: shedengine.Done},
			},
		},
		settings:       TacklerSettings{ModelChoice: shuttleengine.ModelChoice{Model: "claude-resolved", Effort: "low", Version: "v1"}, Timeout: 10 * time.Minute, MaxSpawns: 2},
		fake:           &agentFake{runGUID: "guid-1"},
		snapshot:       WorktreeSnapshot{Head: "abc123", Branch: "task", Dirty: map[string]string{"a.go": "h1"}},
		producers:      []string{"Plan-Draft", "Plan-Write", "Plan-Bouncer", "PR-Gate"},
		envelope:       filepath.Join(root, "stop-envelope.json"),
		reportPath:     filepath.Join(root, "report.md"),
		traceDir:       filepath.Join(root, "traces"),
		driverLog:      filepath.Join(root, "driver.log"),
		traceCopy:      filepath.Join(root, "step.trace.log"),
		stderrPath:     filepath.Join(root, "step.stderr.log"),
		gotoRoutedFrom: true,
	}
}

// tacklerDir returns the path of the fixture's tackler directory.
func (f *tacklerFixture) tacklerDir() string { return filepath.Join(f.root, "tackler") }

// markerPath returns the path of the fixture's marker file.
func (f *tacklerFixture) markerPath() string { return filepath.Join(f.root, "scratch", "tackler.json") }

// attemptDir returns the path of attempt n's directory, for n from 0 to 9.
func (f *tacklerFixture) attemptDir(n int) string {
	return filepath.Join(f.tacklerDir(), "attempt-"+string(rune('0'+n)))
}

// deps returns a tackler call's dependencies over the fixture's current fields.
func (f *tacklerFixture) deps() TacklerDeps {
	producers := make([]shedengine.ProducerDef, len(f.producers))
	for i, name := range f.producers {
		producers[i] = shedengine.ProducerDef{Name: name}
	}
	stencilsDir := f.stencilsDir
	if stencilsDir == "" {
		stencilsDir = filepath.Join(f.t.TempDir(), "stencils")
		stencilkit.SeedInto(f.t, stencilsDir)
	}
	deps := TacklerDeps{
		Closed: func(_ StopKey, spawned time.Time) (bool, error) {
			return f.closed != nil && f.closed(spawned), nil
		},
		ReadStatus:     func() (shedengine.Status, bool, error) { return f.status, true, nil },
		Settings:       f.settings,
		TacklerDir:     f.tacklerDir(),
		AttemptDir:     f.attemptDir,
		MarkerPath:     f.markerPath(),
		Producers:      producers,
		PausedWithin:   func(_, _ time.Time) (time.Duration, error) { return f.paused, f.pausedErr },
		Recipe:         "test: a recipe for the tackler tests",
		GotoRoutedFrom: f.gotoRoutedFrom,
		GotoGuard:      f.gotoGuard,
		Prompt: TacklerPromptInput{
			Slug:       "operator-surface-task",
			ParentName: "tst:beam-b:orch",
			Worktree:   f.root,
			TraceDir:   f.traceDir,
			DriverLog:  f.driverLog,
		},
		StencilsDir: stencilsDir,
		Shuttle:     f.fake,
		Now:         func() time.Time { return f.now },
	}
	if !f.noSnapshot {
		deps.Snapshot = func() (WorktreeSnapshot, error) { return f.snapshot, nil }
	}
	return deps
}

// settle runs one call over the fixture's seams.
func (f *tacklerFixture) settle() (TacklerEnvelope, error) {
	f.t.Helper()
	call, err := NewTacklerCall(f.deps(), TacklerInput{
		RunID:        tacklerTestRun,
		EnvelopePath: f.envelope,
		ReportPath:   f.reportPath,
		TraceCopy:    f.traceCopy,
		StderrPath:   f.stderrPath,
	})
	if err != nil {
		f.t.Fatalf("NewTacklerCall() error = %v; want nil", err)
	}
	return call.Settle()
}

// priorAttempt writes an attempt for the fixture's current stop, with its deadline offset from now.
func (f *tacklerFixture) priorAttempt(number int, deadlineIn time.Duration) TacklerAttempt {
	f.t.Helper()
	attempt := TacklerAttempt{
		Number:     number,
		StopKey:    StopKeyOf(f.status),
		SpawnedAt:  f.now.Add(-5 * time.Minute),
		Deadline:   f.now.Add(deadlineIn),
		StrandGUID: "old-guid",
	}
	if err := WriteTacklerAttempt(f.attemptDir(number), attempt); err != nil {
		f.t.Fatal(err)
	}
	attempt.Dir = f.attemptDir(number)
	return attempt
}

// writeTacklerFile writes text to path, creating its parent directories.
func writeTacklerFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	tacklerResumeVerdict   = "verdict: resume\nreason: the failure was transient\n"
	tacklerHandBackVerdict = "verdict: hand-back\nreason: the design is wrong\nquestion: should the parent widen the task?\n"
)

func TestTacklerCall_SpawnPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		setup func(f *tacklerFixture)
		// wantErr is the sentinel the call returns;
		// empty rows expect an envelope.
		wantErr     error
		wantErrText string
		wantCause   string
		wantVerdict string
		// wantQuestion is a text the envelope's question holds.
		wantQuestion string
		wantStarts   int
		wantAttach   int
		// keepsTacklerDir is set for the row that seeds the attempt records it is refused over.
		keepsTacklerDir bool
	}{
		{
			name:    "tackler_max_spawns 0 starts nothing",
			setup:   func(f *tacklerFixture) { f.settings.MaxSpawns = 0 },
			wantErr: ErrTacklerUnavailable, wantErrText: "tackler spawn budget is 0",
		},
		{
			name: "spent budget starts nothing",
			setup: func(f *tacklerFixture) {
				f.settings.MaxSpawns = 1
				other := TacklerAttempt{Number: 1, StopKey: StopKey{CurrentProducer: "PR-Gate", HistoryLength: 1, State: "awaiting"}}
				if err := WriteTacklerAttempt(f.attemptDir(1), other); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: ErrTacklerUnavailable, wantErrText: "spawn budget spent", keepsTacklerDir: true,
		},
		{
			name:        "fresh stop records the attempt before the start and concludes the verdict",
			setup:       func(f *tacklerFixture) {},
			wantVerdict: TacklerVerdictResume, wantStarts: 1,
		},
		{
			name:        "a recipe wiring no snapshot records an empty one",
			setup:       func(f *tacklerFixture) { f.noSnapshot = true },
			wantVerdict: TacklerVerdictResume, wantStarts: 1,
		},
		{
			name:        "a stop with no report yet renders it as none",
			setup:       func(f *tacklerFixture) { f.reportPath = "" },
			wantVerdict: TacklerVerdictResume, wantStarts: 1,
		},
		{
			name: "a stop with no log paths still gets its verdict",
			setup: func(f *tacklerFixture) {
				f.traceDir, f.driverLog, f.traceCopy, f.stderrPath = "", "", "", ""
			},
			wantVerdict: TacklerVerdictResume, wantStarts: 1,
		},
		{
			name:      "start error reads hand-back died",
			setup:     func(f *tacklerFixture) { f.fake.startErr = errors.New("no pane") },
			wantCause: CauseDied, wantVerdict: TacklerVerdictHandBack,
		},
		{
			name: "timeout with no paused time stops the strand",
			setup: func(f *tacklerFixture) {
				f.fake.waitResult = shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout}
			},
			wantCause: CauseTimeout, wantVerdict: TacklerVerdictHandBack, wantStarts: 1,
		},
		{
			name: "a run ended on an API error stops the strand and reads hand-back",
			setup: func(f *tacklerFixture) {
				f.fake.waitResult = shuttleengine.Result{Outcome: shuttleengine.OutcomeAPIError, APIError: "server_error"}
			},
			wantCause: CauseAPIError, wantVerdict: TacklerVerdictHandBack, wantQuestion: "server_error", wantStarts: 1,
		},
		{
			name: "a codex run timing out over a paused window re-attaches for codex with the deadline moved out",
			setup: func(f *tacklerFixture) {
				f.settings.ModelChoice.Engine = "codex"
				f.paused = 5 * time.Minute
				f.fake.waitResult = shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout}
				f.fake.attachFound = true
			},
			wantVerdict: TacklerVerdictResume, wantStarts: 1, wantAttach: 1,
		},
		{
			name: "timeout over a usage-limit wait re-attaches with the deadline moved out",
			setup: func(f *tacklerFixture) {
				f.fake.usageWait = 5 * time.Minute
				f.fake.waitResult = shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout}
				f.fake.attachFound = true
			},
			wantVerdict: TacklerVerdictResume, wantStarts: 1, wantAttach: 1,
		},
		{
			name: "timeout with an unreadable usage-limit wait counts it as none and stops the strand",
			setup: func(f *tacklerFixture) {
				f.fake.usageWait = 5 * time.Minute
				f.fake.usageWaitErr = errors.New("no run record")
				f.fake.waitResult = shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout}
			},
			wantCause: CauseTimeout, wantVerdict: TacklerVerdictHandBack, wantStarts: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newTacklerFixture(t)
			tt.setup(f)

			type captured struct {
				attempt TacklerAttempt
				marker  TacklerMarker
				prompt  string
			}
			var atWait captured
			var attachSpec shuttleengine.Spec
			writeVerdict := func() {
				writeTacklerFile(t, TacklerVerdictPath(f.attemptDir(1)), tacklerResumeVerdict)
			}
			f.fake.onWait = func(shuttleengine.Spec) {
				atWait.attempt, _ = ReadTacklerAttempt(f.attemptDir(1))
				atWait.marker, _, _ = ReadTacklerMarker(f.markerPath())
				data, _ := os.ReadFile(TacklerPromptPath(f.attemptDir(1)))
				atWait.prompt = string(data)
				if f.fake.waitResult.Outcome == "" {
					writeVerdict()
				}
			}
			f.fake.onAttach = func(spec shuttleengine.Spec) {
				attachSpec = spec
				writeVerdict()
			}

			envelope, err := f.settle()

			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) || !strings.Contains(err.Error(), tt.wantErrText) {
					t.Fatalf("settle() error = %v; want %v naming %q", err, tt.wantErr, tt.wantErrText)
				}
				if len(f.fake.starts) != 0 {
					t.Errorf("starts = %d; want none", len(f.fake.starts))
				}
				if _, statErr := os.Stat(f.attemptDir(1)); !tt.keepsTacklerDir && !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("attempt directory exists after a refusal (stat error %v); want none", statErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("settle() error = %v; want nil", err)
			}
			if envelope.Verdict != tt.wantVerdict || envelope.Cause != tt.wantCause {
				t.Errorf("envelope verdict, cause = %q, %q; want %q, %q", envelope.Verdict, envelope.Cause, tt.wantVerdict, tt.wantCause)
			}
			if !strings.Contains(envelope.Question, tt.wantQuestion) {
				t.Errorf("envelope question = %q; want it to hold %q", envelope.Question, tt.wantQuestion)
			}
			if len(f.fake.starts) != tt.wantStarts || len(f.fake.attaches) != tt.wantAttach {
				t.Errorf("starts, attaches = %d, %d; want %d, %d", len(f.fake.starts), len(f.fake.attaches), tt.wantStarts, tt.wantAttach)
			}
			if len(f.fake.live) != 0 {
				t.Errorf("live strands after the call = %v; want none", f.fake.live)
			}
			if stops := f.fake.runStops + len(f.fake.stoppedGUIDs); stops != tt.wantStarts {
				t.Errorf("stops = %d; want %d, one per started strand", stops, tt.wantStarts)
			}
			for i, gate := range f.fake.gates {
				if len(gate) != 0 {
					t.Errorf("gate of start or attach %d = %d entries; want an ungated tackler", i, len(gate))
				}
			}
			if _, found, _ := ReadTacklerMarker(f.markerPath()); found {
				t.Error("marker still present after the call finished; want it removed")
			}
			if stored, found, err := ReadTacklerEnvelope(TacklerEnvelopePath(f.attemptDir(1))); err != nil || !found || stored != envelope {
				t.Errorf("envelope.json = %+v, found %v, error %v; want the returned envelope %+v", stored, found, err, envelope)
			}
			if tt.wantStarts == 0 {
				return
			}

			spec := f.fake.starts[0]
			verdictPath := TacklerVerdictPath(f.attemptDir(1))
			if spec.Role != TacklerRole || !reflect.DeepEqual(spec.OutputFiles, []string{verdictPath}) || spec.ModelChoice != f.settings.ModelChoice || spec.Timeout != 10*time.Minute {
				t.Errorf("spec = role %q, outputs %v, model %+v, timeout %v; want the tackler role over %q, the resolved model and 10m", spec.Role, spec.OutputFiles, spec.ModelChoice, spec.Timeout, verdictPath)
			}
			if spec.ConfigRole != agentconfig.RoleTackler || spec.Segment != segmentcolor.Coordinator || spec.APIErrorRetries != SettlerAPIErrorRetries {
				t.Errorf("spec config role, segment, API error retries = %q, %q, %d; want the tackler's, the coordinator's and the settlers'", spec.ConfigRole, spec.Segment, spec.APIErrorRetries)
			}
			if len(spec.Skills)+len(spec.Requires) != 0 || spec.Interactive || spec.ForkSubagents || spec.Parent != "" || spec.NameOverride != "" || spec.Display != (render.Display{}) {
				t.Errorf("spec = %+v; want no skills, requirements, interactivity, forks, parent, name override or display", spec)
			}
			for _, want := range []string{"tst:beam-b:orch", "operator-surface-task", "test: a recipe for the tackler tests", f.root, TacklerCaseBriefPath(f.attemptDir(1))} {
				if !strings.Contains(spec.Prompt, want) {
					t.Errorf("prompt does not carry %q", want)
				}
			}
			absent := 0
			for _, path := range []string{f.reportPath, f.traceDir, f.driverLog, f.traceCopy, f.stderrPath} {
				if path == "" {
					absent++
				} else if !strings.Contains(spec.Prompt, path) {
					t.Errorf("prompt does not carry %q", path)
				}
			}
			template, err := stencilstore.Read(stencilkit.Seed(t), "shed-template-tackler")
			if err != nil {
				t.Fatalf("read the tackler stencil: %v", err)
			}
			// The stencil's own text may quote the word, outside the header comment the prompt drops.
			_, body, _ := strings.Cut(string(template), "-->")
			if got, want := strings.Count(spec.Prompt, "`none`"), strings.Count(body, "`none`")+absent; got != want {
				t.Errorf("prompt holds `none` %d times; want %d", got, want)
			}
			if strings.Contains(spec.Prompt, "{{.") {
				t.Error("prompt left a marker unfilled")
			}
			wantEngine, otherEngine := f.wantEngines()
			if spec.PromptEngine != wantEngine {
				t.Errorf("spec.PromptEngine = %q; want %q, the engine the model choice resolves to", spec.PromptEngine, wantEngine)
			}
			stencilkit.RequireEditDirectiveOf(t, stencilkit.Seed(t), spec.Prompt, wantEngine, otherEngine)
			wantSnapshot := f.snapshot
			if f.noSnapshot {
				wantSnapshot = WorktreeSnapshot{}
			}
			wantAttempt := TacklerAttempt{
				Number: 1, StopKey: StopKeyOf(f.status), Snapshot: wantSnapshot, SpawnedAt: f.now, Deadline: f.now.Add(10 * time.Minute),
				StrandGUID: "guid-1", EnvelopePath: f.envelope, ReportPath: f.reportPath, Dir: f.attemptDir(1),
			}
			if !reflect.DeepEqual(atWait.attempt, wantAttempt) {
				t.Errorf("attempt.json at the wait = %+v; want %+v", atWait.attempt, wantAttempt)
			}
			if want := (TacklerMarker{Attempt: 1, StrandGUID: "guid-1", Deadline: f.now.Add(10 * time.Minute)}); atWait.marker != want {
				t.Errorf("marker at the wait = %+v; want %+v", atWait.marker, want)
			}
			if atWait.prompt != spec.Prompt || !strings.Contains(spec.Prompt, verdictPath) || !strings.Contains(spec.Prompt, f.envelope) {
				t.Error("prompt.md does not equal the spec prompt, or the prompt lacks the verdict and envelope paths")
			}
			if tt.wantAttach == 1 {
				if attachSpec.PromptEngine != wantEngine {
					t.Errorf("re-attach PromptEngine = %q; want %q, the engine the model choice resolves to", attachSpec.PromptEngine, wantEngine)
				}
				wantDeadline := f.now.Add(10*time.Minute + f.paused + f.fake.usageWait)
				if attachSpec.Timeout != wantDeadline.Sub(f.now) {
					t.Errorf("re-attach timeout = %v; want %v, the deadline moved out by the paused and usage-limit wait time", attachSpec.Timeout, wantDeadline.Sub(f.now))
				}
				if moved, _ := ReadTacklerAttempt(f.attemptDir(1)); !moved.Deadline.Equal(wantDeadline) {
					t.Errorf("attempt.json deadline = %v; want %v", moved.Deadline, wantDeadline)
				}
			}
		})
	}
}

func TestTacklerCall_RenderFailureSpendsNoSpawn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	f := newTacklerFixture(t)
	f.settings.MaxSpawns = 1
	f.stencilsDir = t.TempDir()

	if _, err := f.settle(); err == nil {
		t.Fatal("settle() over an empty stencils directory error = nil; want the render's error")
	}

	if _, err := os.Stat(f.attemptDir(1)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("attempt directory after the render failure: stat error %v; want none", err)
	}
	if len(f.fake.starts) != 0 {
		t.Errorf("starts after the render failure = %d; want none", len(f.fake.starts))
	}
	f.stencilsDir = ""
	f.fake.onWait = func(shuttleengine.Spec) {
		writeTacklerFile(t, TacklerVerdictPath(f.attemptDir(1)), tacklerResumeVerdict)
	}
	envelope, err := f.settle()
	if err != nil {
		t.Fatalf("second settle() error = %v; want nil", err)
	}
	if len(f.fake.starts) != 1 || envelope.Attempt != 1 || envelope.Verdict != TacklerVerdictResume {
		t.Errorf("second call starts, attempt, verdict = %d, %d, %q; want one fresh spawn as attempt 1 with its resume", len(f.fake.starts), envelope.Attempt, envelope.Verdict)
	}
}

func TestTacklerCall_Rerun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		setup func(f *tacklerFixture, attempt TacklerAttempt)
		// wantErr is the sentinel the call returns;
		// empty rows expect an envelope.
		wantErr error
		// deadlinePassed gives the prior attempt a deadline a minute behind the clock, from a 4m timeout spawned 5m ago.
		deadlinePassed bool
		wantCause      string
		wantAttempt    int
		wantStarts     int
		wantAttaches   int
		wantStopped    []string
		wantTimeout    time.Duration
		// wantDeadlineIn, when set, is the deadline from now the attempt record carries at the attach.
		// wantMarker is whether the marker carries it too.
		wantDeadlineIn time.Duration
		wantMarker     bool
	}{
		{
			name: "verdict on disk is returned with no start and its strand ended",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				writeTacklerFile(t, TacklerVerdictPath(attempt.Dir), tacklerResumeVerdict)
			},
			wantAttempt: 1, wantStopped: []string{"old-guid"},
		},
		{
			name: "verdict on disk with an owned marker ends the marker's strand",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				writeTacklerFile(t, TacklerVerdictPath(attempt.Dir), tacklerResumeVerdict)
				marker := TacklerMarker{Attempt: attempt.Number, StrandGUID: "marker-guid", Deadline: f.now.Add(time.Minute)}
				if err := WriteTacklerMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
			},
			wantAttempt: 1, wantStopped: []string{"marker-guid"},
		},
		{
			name: "live attempt within its deadline is attached for the remaining time",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) {
					writeTacklerFile(t, TacklerVerdictPath(attempt.Dir), tacklerResumeVerdict)
				}
			},
			wantAttempt: 1, wantAttaches: 1, wantTimeout: 5 * time.Minute, wantStopped: []string{"old-guid"},
		},
		{
			name: "attempt with no live run and no verdict reads hand-back missing",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				f.fake.attachFound = false
			},
			wantAttempt: 1, wantAttaches: 1, wantTimeout: 5 * time.Minute, wantCause: CauseMissing,
			wantStopped: []string{"old-guid"},
		},
		{
			name: "marker past its deadline is stopped and reads hand-back timeout",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				marker := TacklerMarker{Attempt: attempt.Number, StrandGUID: "marker-guid", Deadline: f.now.Add(-time.Minute)}
				if err := WriteTacklerMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
			},
			deadlinePassed: true,
			wantAttempt:    1, wantCause: CauseTimeout, wantStopped: []string{"marker-guid"},
		},
		{
			name: "marker past its deadline over a long usage-limit wait is attached for the extended remainder",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				marker := TacklerMarker{Attempt: attempt.Number, StrandGUID: "marker-guid", Deadline: f.now.Add(-time.Minute)}
				if err := WriteTacklerMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
				f.fake.usageWait = 8 * time.Minute
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) {
					writeTacklerFile(t, TacklerVerdictPath(attempt.Dir), tacklerResumeVerdict)
				}
			},
			deadlinePassed: true,
			wantAttempt:    1, wantAttaches: 1, wantTimeout: 7 * time.Minute, wantDeadlineIn: 7 * time.Minute, wantMarker: true,
			wantStopped: []string{"marker-guid"},
		},
		{
			name: "attempt past its deadline with no marker over paused time extends the attempt record only",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				f.paused = 8 * time.Minute
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) {
					writeTacklerFile(t, TacklerVerdictPath(attempt.Dir), tacklerResumeVerdict)
				}
			},
			deadlinePassed: true,
			wantAttempt:    1, wantAttaches: 1, wantTimeout: 7 * time.Minute, wantDeadlineIn: 7 * time.Minute,
			wantStopped: []string{"old-guid"},
		},
		{
			name: "marker past its deadline with an unreadable pause record still extends by the usage-limit wait",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				marker := TacklerMarker{Attempt: attempt.Number, StrandGUID: "marker-guid", Deadline: f.now.Add(-time.Minute)}
				if err := WriteTacklerMarker(f.markerPath(), marker); err != nil {
					t.Fatal(err)
				}
				f.pausedErr = errors.New("pause record unreadable")
				f.fake.usageWait = 8 * time.Minute
				f.fake.attachFound = true
				f.fake.onAttach = func(shuttleengine.Spec) {
					writeTacklerFile(t, TacklerVerdictPath(attempt.Dir), tacklerResumeVerdict)
				}
			},
			deadlinePassed: true,
			wantAttempt:    1, wantAttaches: 1, wantTimeout: 7 * time.Minute, wantDeadlineIn: 7 * time.Minute, wantMarker: true,
			wantStopped: []string{"marker-guid"},
		},
		{
			name: "applied attempt returns ErrTacklerResumeReturned",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				writeTacklerFile(t, TacklerVerdictPath(attempt.Dir), tacklerResumeVerdict)
				if err := MarkTacklerApplied(attempt.Dir); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: ErrTacklerResumeReturned,
		},
		{
			name: "attempt already handed to the parent is skipped for a fresh one",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				writeTacklerFile(t, TacklerVerdictPath(attempt.Dir), tacklerHandBackVerdict)
				f.closed = func(time.Time) bool { return true }
				f.fake.onWait = func(shuttleengine.Spec) {
					writeTacklerFile(t, TacklerVerdictPath(f.attemptDir(2)), tacklerResumeVerdict)
				}
			},
			wantAttempt: 2, wantStarts: 1,
		},
		{
			name: "attempt already handed to the parent still counts toward the budget",
			setup: func(f *tacklerFixture, attempt TacklerAttempt) {
				f.settings.MaxSpawns = 1
				f.closed = func(time.Time) bool { return true }
			},
			wantErr: ErrTacklerUnavailable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newTacklerFixture(t)
			deadlineIn := 5 * time.Minute
			if tt.deadlinePassed {
				deadlineIn = -time.Minute
				f.settings.Timeout = 4 * time.Minute
			}
			tt.setup(f, f.priorAttempt(1, deadlineIn))
			var atAttach struct {
				attempt     TacklerAttempt
				marker      TacklerMarker
				markerFound bool
			}
			setupOnAttach := f.fake.onAttach
			f.fake.onAttach = func(spec shuttleengine.Spec) {
				atAttach.attempt, _ = ReadTacklerAttempt(f.attemptDir(1))
				atAttach.marker, atAttach.markerFound, _ = ReadTacklerMarker(f.markerPath())
				if setupOnAttach != nil {
					setupOnAttach(spec)
				}
			}

			envelope, err := f.settle()

			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("settle() error = %v; want %v", err, tt.wantErr)
				}
				if len(f.fake.starts) != 0 {
					t.Errorf("starts = %d; want none", len(f.fake.starts))
				}
				return
			}
			if err != nil {
				t.Fatalf("settle() error = %v; want nil", err)
			}
			if envelope.Attempt != tt.wantAttempt || envelope.Cause != tt.wantCause {
				t.Errorf("envelope attempt, cause = %d, %q; want %d, %q", envelope.Attempt, envelope.Cause, tt.wantAttempt, tt.wantCause)
			}
			if len(f.fake.starts) != tt.wantStarts || len(f.fake.attaches) != tt.wantAttaches {
				t.Errorf("starts, attaches = %d, %d; want %d, %d", len(f.fake.starts), len(f.fake.attaches), tt.wantStarts, tt.wantAttaches)
			}
			if !reflect.DeepEqual(f.fake.stoppedGUIDs, tt.wantStopped) {
				t.Errorf("stopped strands = %v; want %v", f.fake.stoppedGUIDs, tt.wantStopped)
			}
			if tt.wantAttaches == 1 && f.fake.attaches[0].Timeout != tt.wantTimeout {
				t.Errorf("attach timeout = %v; want %v", f.fake.attaches[0].Timeout, tt.wantTimeout)
			}
			if tt.wantDeadlineIn != 0 {
				wantDeadline := f.now.Add(tt.wantDeadlineIn)
				if !atAttach.attempt.Deadline.Equal(wantDeadline) {
					t.Errorf("attempt.json deadline at the attach = %v; want %v", atAttach.attempt.Deadline, wantDeadline)
				}
				if atAttach.markerFound != tt.wantMarker {
					t.Errorf("marker present at the attach = %v; want %v", atAttach.markerFound, tt.wantMarker)
				}
				if tt.wantMarker && !atAttach.marker.Deadline.Equal(wantDeadline) {
					t.Errorf("marker deadline at the attach = %v; want %v", atAttach.marker.Deadline, wantDeadline)
				}
			}
		})
	}
}

func TestTacklerCall_VerdictOutcomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		verdict   string
		caseBrief string
		state     shedengine.State
		// noRoutedFrom leaves GotoRoutedFrom false, so a goto may name only the current row.
		noRoutedFrom bool
		// guard is the told goto guard, nil for none;
		// wantReason is the text the rejected verdict's reason must contain.
		guard       shedengine.GotoGuard
		wantVerdict string
		wantCause   string
		wantReason  string
		wantGoto    string
		wantBrief   bool
	}{
		{name: "resume at an error stop", verdict: tacklerResumeVerdict, wantVerdict: TacklerVerdictResume},
		{
			name: "resume with a goto a refusing guard rejects", verdict: "verdict: resume\nreason: r\ngoto: Plan-Bouncer\n",
			guard:       func(string) (string, error) { return "a settled review would re-run", nil },
			wantVerdict: TacklerVerdictHandBack, wantCause: CausePrecondition, wantReason: "a settled review would re-run",
		},
		{
			name: "resume with a goto an erroring guard rejects", verdict: "verdict: resume\nreason: r\ngoto: Plan-Bouncer\n",
			guard:       func(string) (string, error) { return "", errors.New("the settle record is unreadable") },
			wantVerdict: TacklerVerdictHandBack, wantCause: CausePrecondition, wantReason: "the settle record is unreadable",
		},
		{
			name: "resume with a goto to the last history entry's producer", verdict: "verdict: resume\nreason: r\ngoto: Plan-Write\n",
			wantVerdict: TacklerVerdictResume, wantGoto: "Plan-Write",
		},
		{
			name: "resume with a goto to the routed-from row when the recipe forbids it", verdict: "verdict: resume\nreason: r\ngoto: Plan-Write\n", noRoutedFrom: true,
			wantVerdict: TacklerVerdictHandBack, wantCause: CausePrecondition,
		},
		{
			name: "resume with a goto to the current row when the recipe forbids the routed-from row", verdict: "verdict: resume\nreason: r\ngoto: Plan-Bouncer\n", noRoutedFrom: true,
			wantVerdict: TacklerVerdictResume, wantGoto: "Plan-Bouncer",
		},
		{
			name: "resume with a goto to another earlier row", verdict: "verdict: resume\nreason: r\ngoto: Plan-Draft\n",
			wantVerdict: TacklerVerdictHandBack, wantCause: CausePrecondition,
		},
		{
			name: "resume with a goto the shed refuses", verdict: "verdict: resume\nreason: r\ngoto: Plan-Bouncer\n", state: shedengine.StateAwaiting,
			wantVerdict: TacklerVerdictHandBack, wantCause: CausePrecondition,
		},
		{
			name: "resume at a blocked stop without a goto", verdict: tacklerResumeVerdict, state: shedengine.StateBlocked,
			wantVerdict: TacklerVerdictHandBack, wantCause: CausePrecondition,
		},
		{name: "hand-back with a question", verdict: tacklerHandBackVerdict, wantVerdict: TacklerVerdictHandBack},
		{
			name: "hand-back without a question", verdict: "verdict: hand-back\nreason: r\n",
			wantVerdict: TacklerVerdictHandBack, wantCause: tacklerCauseQuestion,
		},
		{
			name: "escalate with an empty case brief", verdict: "verdict: escalate\nreason: r\n", caseBrief: "",
			wantVerdict: TacklerVerdictHandBack, wantCause: tacklerCauseCaseBrief,
		},
		{
			name: "escalate with a case brief", verdict: "verdict: escalate\nreason: r\n", caseBrief: "# Case\nhypothesis: the build is stale\n",
			wantVerdict: TacklerVerdictEscalate, wantBrief: true,
		},
		{
			name: "undecodable verdict", verdict: "verdict: [unclosed\n",
			wantVerdict: TacklerVerdictHandBack, wantCause: CauseUnparseable,
		},
		{
			name: "unknown verdict word", verdict: "verdict: ponder\nreason: r\n",
			wantVerdict: TacklerVerdictHandBack, wantCause: CauseUnparseable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newTacklerFixture(t)
			f.gotoRoutedFrom = !tt.noRoutedFrom
			f.gotoGuard = tt.guard
			if tt.state != "" {
				f.status.State = tt.state
			}
			f.fake.onWait = func(shuttleengine.Spec) {
				dir := f.attemptDir(1)
				writeTacklerFile(t, TacklerVerdictPath(dir), tt.verdict)
				if strings.HasPrefix(tt.verdict, "verdict: escalate") {
					writeTacklerFile(t, TacklerCaseBriefPath(dir), tt.caseBrief)
				}
			}

			envelope, err := f.settle()

			if err != nil {
				t.Fatalf("settle() error = %v; want nil", err)
			}
			if envelope.Verdict != tt.wantVerdict || envelope.Cause != tt.wantCause || envelope.Goto != tt.wantGoto {
				t.Errorf("envelope verdict, cause, goto = %q, %q, %q; want %q, %q, %q", envelope.Verdict, envelope.Cause, envelope.Goto, tt.wantVerdict, tt.wantCause, tt.wantGoto)
			}
			if !strings.Contains(envelope.Reason, tt.wantReason) {
				t.Errorf("envelope reason = %q; want it to contain %q", envelope.Reason, tt.wantReason)
			}
			wantBriefPath := ""
			if tt.wantBrief {
				wantBriefPath = TacklerCaseBriefPath(f.attemptDir(1))
			}
			if envelope.CaseBriefPath != wantBriefPath {
				t.Errorf("envelope case brief path = %q; want %q", envelope.CaseBriefPath, wantBriefPath)
			}
			if tt.wantCause != "" && envelope.Question == "" {
				t.Error("a hand-back the call made carries no question for the run's parent")
			}
			prompt, readErr := os.ReadFile(TacklerPromptPath(f.attemptDir(1)))
			if readErr != nil {
				t.Fatalf("read the spawn's prompt file: %v", readErr)
			}
			if got := strings.Contains(string(prompt), "`Plan-Write`"); got == tt.noRoutedFrom {
				t.Errorf("prompt names the routed-from row = %v with noRoutedFrom %v; want it named exactly when the recipe allows it", got, tt.noRoutedFrom)
			}
		})
	}
}
