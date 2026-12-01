package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// TestMustUseLLMDriverArm asserts that the go and empty driver values select the detached-spawn (go) arm.
// The llm value selects the strand launch instead.
// The go driver is both the default and the zero-config answer for this two-value switch.
//
//testtiming:keep pins the go and empty driver values selecting the detached-spawn arm and the llm value the strand launch; its covering test runs the llm arm without asserting the switch
func TestMustUseLLMDriverArm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		driver string
		want   bool
	}{
		{"Go_SelectsDetachedSpawnArm", shedrun.DriverGo, false},
		{"Empty_SelectsDetachedSpawnArm", "", false},
		{"LLM_SelectsStrandLaunch", shedrun.DriverLLM, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mustUseLLMDriverArm(tt.driver); got != tt.want {
				t.Errorf("mustUseLLMDriverArm(%q) = %v; want %v", tt.driver, got, tt.want)
			}
		})
	}
}

// stubDriverHandle is a minimal driverHandle with a fixed GUID and run directory.
type stubDriverHandle struct {
	guid   string
	runDir string
}

func (h stubDriverHandle) StrandGUID() string { return h.guid }
func (h stubDriverHandle) RunDir() string     { return h.runDir }

// fakeDriverStarter records the spec it was started with and returns a canned handle or error.
type fakeDriverStarter struct {
	gotSpec  shuttleengine.Spec
	called   bool
	handle   driverHandle
	startErr error
}

// EngineName names the choice's own engine, and claude for a choice naming none.
func (f *fakeDriverStarter) EngineName(choice shuttleengine.ModelChoice) string {
	if choice.Engine == "" {
		return "claude"
	}
	return choice.Engine
}

func (f *fakeDriverStarter) StartDriver(spec shuttleengine.Spec) (driverHandle, error) {
	f.called = true
	f.gotSpec = spec
	if f.startErr != nil {
		return nil, f.startErr
	}
	return f.handle, nil
}

// fakeDriverPaneProbeForArm is a driverPaneProbe stub.
// It records when RemoveDriverStrand is called, so tests can assert removal before start ordering.
type fakeDriverPaneProbeForArm struct {
	removeCalled bool
	removeGUID   string
	removeErr    error
	order        *[]string
}

func (f *fakeDriverPaneProbeForArm) Strands() ([]reedengine.StrandStatus, error) {
	return nil, nil
}

func (f *fakeDriverPaneProbeForArm) RemoveDriverStrand(guid string) error {
	f.removeCalled = true
	f.removeGUID = guid
	if f.order != nil {
		*f.order = append(*f.order, "remove")
	}
	return f.removeErr
}

// newTestLLMArmReceiver builds a *loomCLI bare enough to drive startLLMDriverArm.
// The location is a real *lymcwd.Location, a plain value with no filesystem behind it beyond t.TempDir().
// The config is zero, so loomengine.ResolveDriver defers to the engine default and never touches the registry.
// The given fakes are wired as the two driver seams.
func newTestLLMArmReceiver(t *testing.T, starter driverStarter, probe driverPaneProbe) *loomCLI {
	t.Helper()
	dir := t.TempDir()
	stencilsDir := filepath.Join(dir, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	stencilkit.SeedEngineBlockCopies(t, stencilsDir, "fake")
	return &loomCLI{
		location:        &lymcwd.Location{HubPath: dir, WorktreeName: "pair", AnchorRel: "."},
		runDeps:         websterengine.RunDeps{Geom: websterengine.Geometry{StencilsDir: stencilsDir}},
		parentName:      "hub:orch",
		cfg:             loomengine.Config{},
		registry:        modelspec.Registry{},
		driverStarter:   starter,
		driverPaneProbe: probe,
	}
}

// TestStartLLMDriverArm drives the llm arm through the two seams with a fake starter and probe.
//
//testtiming:keep pins the llm arm composing the started spec and addressing the run by slug, removing a dead corpse before the start, and propagating a starter or corpse-removal error without reaching the starter; the covering tests drive the arm through the whole bootstrap without asserting the spec
func TestStartLLMDriverArm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// With no corpse to remove (driverStrandNone), the started spec carries the composed prompt:
	// the report path and the driver strand's own name.
	// The literal "self" never reaches the prompt.
	// The arm resolves it to the worktree slug for both the prompt and the report path.
	t.Run("no corpse composes the spec, addresses the run by slug and starts", func(t *testing.T) {
		starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-new", runDir: "/run/dir"}}
		probe := &fakeDriverPaneProbeForArm{}
		c := newTestLLMArmReceiver(t, starter, probe)

		handle, err := c.startLLMDriverArm(driverStrandNone, "", shedrun.SelfRunID)
		if err != nil {
			t.Fatalf("startLLMDriverArm() error = %v; want nil", err)
		}
		if !starter.called {
			t.Fatal("startLLMDriverArm() did not call the driverStarter seam")
		}
		if probe.removeCalled {
			t.Error("startLLMDriverArm() called RemoveDriverStrand with no corpse to remove (driverStrandNone); want it untouched")
		}
		if starter.gotSpec.NameOverride != driverStrandDisplayName {
			t.Errorf("started spec.NameOverride = %q; want %q", starter.gotSpec.NameOverride, driverStrandDisplayName)
		}
		if len(starter.gotSpec.OutputFiles) != 1 {
			t.Fatalf("started spec.OutputFiles = %v; want a single-entry slice", starter.gotSpec.OutputFiles)
		}
		if handle.StrandGUID() != "g-new" {
			t.Errorf("startLLMDriverArm() handle.StrandGUID() = %q; want %q", handle.StrandGUID(), "g-new")
		}
		prompt := starter.gotSpec.Prompt
		if !strings.Contains(prompt, "run `pair`") {
			t.Errorf("prompt = %q; want it to name the slug run-id \"pair\"", prompt)
		}
		if strings.Contains(prompt, `"self"`) || strings.Contains(prompt, string(filepath.Separator)+"self"+string(filepath.Separator)) {
			t.Errorf("prompt = %q; want no literal self run-id or report path segment", prompt)
		}
		if !strings.Contains(prompt, "lym reed remove --name driver --detach") {
			t.Errorf("prompt = %q; want the teardown command", prompt)
		}
	})

	// The prompt and the spec follow the engine the starter resolves the choice to.
	t.Run("a codex choice renders the codex prompt and names the codex engine", func(t *testing.T) {
		starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-new", runDir: "/run/dir"}}
		c := newTestLLMArmReceiver(t, starter, &fakeDriverPaneProbeForArm{})
		c.cfg.Driver = "codex-driver"
		c.registry = modelspec.Registry{"codex-driver": {Engine: "codex", Model: "gpt-5"}}

		if _, err := c.startLLMDriverArm(driverStrandNone, "", shedrun.SelfRunID); err != nil {
			t.Fatalf("startLLMDriverArm() error = %v; want nil", err)
		}
		if starter.gotSpec.PromptEngine != "codex" {
			t.Errorf("started spec.PromptEngine = %q; want %q", starter.gotSpec.PromptEngine, "codex")
		}
		stencilkit.RequireEditDirectiveOf(t, c.runDeps.Geom.StencilsDir, starter.gotSpec.Prompt, "codex", "claude")
	})

	// A relaunch that started first and removed second would leave two strands under one name.
	// reed's add has no upsert semantics to reconcile them.
	t.Run("a dead corpse is removed before the start", func(t *testing.T) {
		var order []string
		probe := &fakeDriverPaneProbeForArm{order: &order}
		starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-new", runDir: "/run/dir"}}
		c := newTestLLMArmReceiver(t, orderingStarter{starter: starter, order: &order}, probe)

		if _, err := c.startLLMDriverArm(driverStrandDead, "g-dead", "self"); err != nil {
			t.Fatalf("startLLMDriverArm() error = %v; want nil", err)
		}
		if !probe.removeCalled {
			t.Fatal("startLLMDriverArm() did not remove the dead driver strand")
		}
		if probe.removeGUID != "g-dead" {
			t.Errorf("RemoveDriverStrand called with guid %q; want %q", probe.removeGUID, "g-dead")
		}
		if len(order) != 2 || order[0] != "remove" || order[1] != "start" {
			t.Errorf("call order = %v; want [remove start]", order)
		}
	})

	t.Run("the starter error propagates", func(t *testing.T) {
		wantErr := errors.New("start failed")
		c := newTestLLMArmReceiver(t, &fakeDriverStarter{startErr: wantErr}, &fakeDriverPaneProbeForArm{})

		_, err := c.startLLMDriverArm(driverStrandNone, "", "self")
		if !errors.Is(err, wantErr) {
			t.Errorf("startLLMDriverArm() error = %v; want %v", err, wantErr)
		}
	})

	// The refusal comes from shuttle's Start over an engine that meets no requirement, before any pane exists.
	// The message names the loom.driver key in place of the generic way forward.
	t.Run("a requirements refusal names the driver key and adds no strand", func(t *testing.T) {
		reed := &shuttlefake.Reed{}
		root := t.TempDir()
		runner := shuttleengine.NewRunner(reed, shuttlefake.EngineSet(&shuttlefake.Engine{}), root, root, shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
		c := newTestLLMArmReceiver(t, runnerDriverStarter{runner: runner}, &fakeDriverPaneProbeForArm{})

		_, err := c.startLLMDriverArm(driverStrandNone, "", "self")
		if !errors.Is(err, shuttleengine.ErrRequirementsUnmet) {
			t.Fatalf("startLLMDriverArm() error = %v; want errors.Is(err, ErrRequirementsUnmet)", err)
		}
		for _, want := range []string{`engine "fake"`, "driver", "lym config loom"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("startLLMDriverArm() error = %q; want it to contain %q", err, want)
			}
		}
		if len(reed.AddedSpecs) != 0 {
			t.Errorf("reed AddStrand calls = %d; want none before the refusal", len(reed.AddedSpecs))
		}
	})

	t.Run("a corpse-removal error propagates and never reaches the starter", func(t *testing.T) {
		wantErr := errors.New("remove failed")
		starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-new"}}
		c := newTestLLMArmReceiver(t, starter, &fakeDriverPaneProbeForArm{removeErr: wantErr})

		_, err := c.startLLMDriverArm(driverStrandDead, "g-dead", "self")
		if !errors.Is(err, wantErr) {
			t.Errorf("startLLMDriverArm() error = %v; want %v", err, wantErr)
		}
		if starter.called {
			t.Error("startLLMDriverArm() called the starter seam despite the corpse removal failing")
		}
	})
}

// orderingStarter wraps a fakeDriverStarter and additionally appends to a shared order slice.
// A test can then assert relative ordering against a second seam's own recorded calls.
type orderingStarter struct {
	starter *fakeDriverStarter
	order   *[]string
}

func (o orderingStarter) EngineName(choice shuttleengine.ModelChoice) string {
	return o.starter.EngineName(choice)
}

func (o orderingStarter) StartDriver(spec shuttleengine.Spec) (driverHandle, error) {
	*o.order = append(*o.order, "start")
	return o.starter.StartDriver(spec)
}

// fakeDriverPaneProbeFull is a fully configurable driverPaneProbe stub:
// it drives runDriverSpawnAndWait's llm-arm failure sites and success path.
type fakeDriverPaneProbeFull struct {
	strandsFn    func() ([]reedengine.StrandStatus, error)
	removeErr    error
	removeCalled bool
	removeGUID   string
	order        *[]string
}

func (f *fakeDriverPaneProbeFull) Strands() ([]reedengine.StrandStatus, error) {
	return f.strandsFn()
}

func (f *fakeDriverPaneProbeFull) RemoveDriverStrand(guid string) error {
	f.removeCalled = true
	f.removeGUID = guid
	if f.order != nil {
		*f.order = append(*f.order, "remove")
	}
	return f.removeErr
}

// noStrands returns an empty, error-free slice, the common "nothing tracked yet" answer.
// The failure-site cases below need it from every consumer except the one under test.
func noStrands() ([]reedengine.StrandStatus, error) { return nil, nil }

// newTestSpawnAndWaitReceiver builds a *loomCLI bare enough to drive runDriverSpawnAndWait:
// it also returns the real bootstrap lock path that runDriverSpawnAndWait acquires and releases.
func newTestSpawnAndWaitReceiver(t *testing.T, starter driverStarter, probe driverPaneProbe) (*loomCLI, string) {
	t.Helper()
	dir := t.TempDir()
	worktreeDir := filepath.Join(dir, "pair")
	if err := os.MkdirAll(worktreeDir, 0o755); err != nil {
		t.Fatalf("mkdir worktree dir: %v", err)
	}
	// Not shedrun.ScratchDir(loc, "self"): the mkdir-failure case occupies that exact path with a blocker file.
	runLockDir := filepath.Join(worktreeDir, ".lym", "run-lock-dir")
	if err := os.MkdirAll(runLockDir, 0o755); err != nil {
		t.Fatalf("mkdir run lock dir: %v", err)
	}
	stencilsDir := filepath.Join(dir, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	stencilkit.SeedEngineBlockCopies(t, stencilsDir, "fake")
	c := &loomCLI{
		location:        &lymcwd.Location{HubPath: dir, WorktreeName: "pair", AnchorRel: "."},
		runDeps:         websterengine.RunDeps{Geom: websterengine.Geometry{StencilsDir: stencilsDir}},
		runID:           "self",
		cfg:             loomengine.Config{},
		registry:        modelspec.Registry{},
		driverStarter:   starter,
		driverPaneProbe: probe,
		midMerge: func(*lymcwd.Location) (fabriclayout.MidMergeState, error) {
			return fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeNone}, nil
		},
		shedPaths: shedbuild.ShedPaths{
			LockPath:       filepath.Join(runLockDir, "run.lock"),
			StatusPath:     filepath.Join(runLockDir, "status.json"),
			StatusLockPath: filepath.Join(runLockDir, "status.json.lock"),
		},
	}
	bootstrapLockPath := filepath.Join(dir, "bootstrap.lock")
	return c, bootstrapLockPath
}

// acquireTestBootstrapLock acquires the bootstrap lock a test drives runDriverSpawnAndWait against.
func acquireTestBootstrapLock(t *testing.T, path string) *lock.FileLock {
	t.Helper()
	l, err := lock.AcquireWriteLock(path)
	if err != nil {
		t.Fatalf("acquire test bootstrap lock: %v", err)
	}
	return l
}

// assertBootstrapLockReleased asserts that the bootstrap lock at path can be re-acquired.
// Re-acquiring is the only observable proof, from outside the function under test, that it released the lock.
// A leaked bootstrap lock wedges every later start in that worktree and shows up only on the second invocation.
// Each failure site runs this assertion itself rather than leaving the check to review.
func assertBootstrapLockReleased(t *testing.T, path string) {
	t.Helper()
	fl, ok, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		t.Fatalf("re-acquire bootstrap lock at %q: %v", path, err)
	}
	if !ok {
		t.Errorf("bootstrap lock at %q was not released", path)
		return
	}
	_ = fl.Release()
}

// noopLockHeld is the go arm's handshake seam, filled in for the llm arm, which never reaches it.
// Its return value is never observed; it exists only to satisfy runDriverSpawnAndWait's signature.
func noopLockHeld() (bool, error) { return false, nil }

// TestRunDriverSpawnAndWait_LLMArm_ReleasesLockOnFailure asserts that every failure site of the llm arm
// returns false and releases the bootstrap lock.
// A leaked lock wedges every later start in the worktree and is invisible until the second invocation,
// so each site is checked individually.
func TestRunDriverSpawnAndWait_LLMArm_ReleasesLockOnFailure(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	deadStrand := func() ([]reedengine.StrandStatus, error) {
		return []reedengine.StrandStatus{{GUID: "g-dead", Name: driverStrandDisplayName, Live: false}}, nil
	}
	retiringStrand := func() ([]reedengine.StrandStatus, error) {
		return []reedengine.StrandStatus{{GUID: "g-retiring", Name: driverStrandDisplayName, PaneID: "%0", Live: true, Retiring: true}}, nil
	}
	// rerunStart is the retry clause as the JSON envelope escapes it.
	const rerunStart = `re-run \"lym loom start\"`
	tests := []struct {
		name string
		// strands, removeErr and startErr configure the probe and starter seams; a nil strands answers no strands.
		strands   func() ([]reedengine.StrandStatus, error)
		removeErr error
		startErr  error
		// mutate breaks the receiver, or the disk it works on, before the call.
		mutate            func(t *testing.T, c *loomCLI)
		wantRemoveCalled  bool
		wantStarterCalled bool
		wantOutput        string
	}{
		{
			// modelspec.Parse rejects whitespace.
			name:   "driver settings resolution",
			mutate: func(_ *testing.T, c *loomCLI) { c.cfg.Driver = "bad spec with a space" },
		},
		{
			name: "run-lock probe",
			mutate: func(t *testing.T, c *loomCLI) {
				c.shedPaths.LockPath = filepath.Join(t.TempDir(), "missing", "run.lock")
			},
			wantOutput: rerunStart,
		},
		{
			name:       "strand read",
			strands:    func() ([]reedengine.StrandStatus, error) { return nil, errors.New("strand read failed") },
			wantOutput: rerunStart,
		},
		{
			name:             "retiring strand removal",
			strands:          retiringStrand,
			removeErr:        errors.New("remove failed"),
			wantRemoveCalled: true,
			wantOutput:       rerunStart,
		},
		{
			// A non-empty directory where the park marker belongs makes its removal fail.
			name: "stale park marker removal",
			mutate: func(t *testing.T, c *loomCLI) {
				marker := shedrun.ParkMarker(c.location, shedrun.ResolveRunID(c.location, c.runID))
				if err := os.MkdirAll(filepath.Join(marker, "blocker"), 0o755); err != nil {
					t.Fatalf("mkdir blocker under the marker path: %v", err)
				}
			},
			wantOutput: rerunStart,
		},
		{
			// The corpse removal happens before the run start when the strand action is dead,
			// so the starter must never be reached when the removal itself fails.
			name:             "corpse removal",
			strands:          deadStrand,
			removeErr:        errors.New("remove failed"),
			wantRemoveCalled: true,
		},
		{
			// A plain file where shedrun.DriveReportsDir belongs makes os.MkdirAll fail with "not a directory".
			name: "report directory mkdir",
			mutate: func(t *testing.T, c *loomCLI) {
				scratchDir := shedrun.DriveReportsDir(c.location, c.runID)
				if err := os.MkdirAll(filepath.Dir(scratchDir), 0o755); err != nil {
					t.Fatalf("mkdir scratch dir's parent: %v", err)
				}
				if err := os.WriteFile(scratchDir, []byte("blocker"), 0o644); err != nil {
					t.Fatalf("write blocker file at %q: %v", scratchDir, err)
				}
			},
		},
		{
			name:              "run start",
			startErr:          errors.New("start failed"),
			wantStarterCalled: true,
		},
		{
			// StartDriver blocks through shuttle's startup probe and returns the not-ready error directly.
			// A not-ready provider therefore surfaces as an ordinary starter-seam error;
			// the failed-start refusal reports it on the envelope unchanged.
			name:              "not-ready start",
			startErr:          errors.New("shuttle: start: the provider never became ready (run dir /run/dir, strand g-run)"),
			wantStarterCalled: true,
			wantOutput:        "shuttle: start: the provider never became ready (run dir /run/dir, strand g-run)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			strands := tt.strands
			if strands == nil {
				strands = noStrands
			}
			starter := &fakeDriverStarter{startErr: tt.startErr}
			probe := &fakeDriverPaneProbeFull{strandsFn: strands, removeErr: tt.removeErr}
			c, bootstrapLockPath := newTestSpawnAndWaitReceiver(t, starter, probe)
			if tt.mutate != nil {
				tt.mutate(t, c)
			}

			bootstrapLock := acquireTestBootstrapLock(t, bootstrapLockPath)
			var out bytes.Buffer
			ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &out, shedrun.DriverLLM, bootstrapLock, noopLockHeld, nil)

			if ok {
				t.Error("runDriverSpawnAndWait() = true; want false")
			}
			if probe.removeCalled != tt.wantRemoveCalled {
				t.Errorf("corpse removal attempted = %v; want %v", probe.removeCalled, tt.wantRemoveCalled)
			}
			if starter.called != tt.wantStarterCalled {
				t.Errorf("starter seam reached = %v; want %v", starter.called, tt.wantStarterCalled)
			}
			if !strings.Contains(out.String(), tt.wantOutput) {
				t.Errorf("envelope output = %q; want it to contain %q", out.String(), tt.wantOutput)
			}
			assertBootstrapLockReleased(t, bootstrapLockPath)
		})
	}
}

// TestRunDriverSpawnAndWait_LiveRetiringDriverIsRemovedThenReplaced pins the removal of a live retiring driver strand.
// It removes the strand by guid before a fresh driver starts, rather than adopting it.
func TestRunDriverSpawnAndWait_LiveRetiringDriverIsRemovedThenReplaced(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var order []string
	retiring := func() ([]reedengine.StrandStatus, error) {
		return []reedengine.StrandStatus{{GUID: "g-retiring", Name: driverStrandDisplayName, PaneID: "%0", Live: true, Retiring: true}}, nil
	}
	probe := &fakeDriverPaneProbeFull{strandsFn: retiring, order: &order}
	starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-new", runDir: "/run/dir"}}
	c, bootstrapLockPath := newTestSpawnAndWaitReceiver(t, orderingStarter{starter: starter, order: &order}, probe)

	bootstrapLock := acquireTestBootstrapLock(t, bootstrapLockPath)
	ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &bytes.Buffer{}, shedrun.DriverLLM, bootstrapLock, noopLockHeld, nil)
	defer func() { _ = bootstrapLock.Release() }()

	if !ok {
		t.Fatal("runDriverSpawnAndWait() = false; want true")
	}
	if probe.removeGUID != "g-retiring" {
		t.Errorf("RemoveDriverStrand called with guid %q; want %q", probe.removeGUID, "g-retiring")
	}
	if len(order) != 2 || order[0] != "remove" || order[1] != "start" {
		t.Errorf("call order = %v; want [remove start]", order)
	}
}

// TestRunDriverSpawnAndWait_LLMArm_NeverConsultsTheRunLockHandshake pins the llm arm's asymmetry with the go arm.
// The test's lock-held seam counts calls, and a successful llm-arm run must leave the count at zero.
// A later refactor that unifies the arms into a shared helper reaching the handshake fails here;
// it would otherwise silently reintroduce the race the handshake decision exists to avoid.
//
//testtiming:keep pins the llm arm never consulting the go arm's run-lock handshake, the deliberate asymmetry between the arms that a later unifying refactor would break; the covering test counts no handshake calls
func TestRunDriverSpawnAndWait_LLMArm_NeverConsultsTheRunLockHandshake(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-run", runDir: "/run/dir"}}
	probe := &fakeDriverPaneProbeFull{strandsFn: noStrands}
	c, bootstrapLockPath := newTestSpawnAndWaitReceiver(t, starter, probe)

	lockHeldCalls := 0
	countingLockHeld := func() (bool, error) {
		lockHeldCalls++
		return true, nil
	}

	bootstrapLock := acquireTestBootstrapLock(t, bootstrapLockPath)
	ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &bytes.Buffer{}, shedrun.DriverLLM, bootstrapLock, countingLockHeld, nil)

	if !ok {
		t.Fatal("runDriverSpawnAndWait() = false; want true (this scenario is a clean success)")
	}
	if lockHeldCalls != 0 {
		t.Errorf("the go arm's lockHeld seam was consulted %d time(s) on an llm-seeded bootstrap; want 0", lockHeldCalls)
	}
	_ = bootstrapLock.Release()
}

// parkedStrands answers a table holding one driver strand, live or dead.
func parkedStrands(live bool) func() ([]reedengine.StrandStatus, error) {
	return func() ([]reedengine.StrandStatus, error) {
		return []reedengine.StrandStatus{{GUID: "g-drv", Name: driverStrandDisplayName, Live: live}}, nil
	}
}

// newResumeBranchReceiver builds a runDriverSpawnAndWait receiver carrying a sender and a no-op resume wait,
// and it writes a park marker to disk.
func newResumeBranchReceiver(t *testing.T, starter driverStarter, probe driverPaneProbe, sender *fakeDriverSender) (*loomCLI, string, string) {
	t.Helper()
	c, bootstrapLockPath := newTestSpawnAndWaitReceiver(t, starter, probe)
	c.driverSender = sender
	c.driverResumeWait = func() {}
	marker := shedrun.ParkMarker(c.location, shedrun.ResolveRunID(c.location, c.runID))
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatalf("mkdir marker dir: %v", err)
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	return c, bootstrapLockPath, marker
}

// voucherOnDisk reads the handoff voucher the receiver's location names, reporting whether one exists.
func voucherOnDisk(t *testing.T, c *loomCLI) (handoffVoucher, bool) {
	t.Helper()
	if _, err := os.Stat(loomengine.LoomHandoffVoucher(c.location)); errors.Is(err, os.ErrNotExist) {
		return handoffVoucher{}, false
	}
	voucher, found, err := state.ReadJSON[handoffVoucher](loomengine.LoomHandoffVoucher(c.location), loomengine.LoomHandoffVoucherLock(c.location))
	if err != nil {
		t.Fatalf("read handoff voucher: %v", err)
	}
	return voucher, found
}

func TestRunDriverSpawnAndWait_SpawnVouchesForTheResume(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		tierTwoOn   bool
		priorVouch  bool
		wantVoucher bool
	}{
		{"tier 2 on writes the voucher", true, false, true},
		{"tier 2 on replaces an earlier voucher", true, true, true},
		{"tier 2 off writes none", false, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-new", runDir: "/run/dir"}}
			c, lockPath := newTestSpawnAndWaitReceiver(t, starter, &fakeDriverPaneProbeFull{strandsFn: noStrands})
			if tc.tierTwoOn {
				c.frictionDir = t.TempDir()
			}
			history := []shedengine.HistoryEntry{{Producer: "plan"}, {Producer: "implement"}}
			if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: shedengine.StateRunning, History: history}); err != nil {
				t.Fatalf("write status: %v", err)
			}
			if tc.priorVouch {
				recordHandoffVoucher(loomengine.LoomHandoffVoucher(c.location), loomengine.LoomHandoffVoucherLock(c.location), 99, shedengine.StateFailed)
			}

			bootstrapLock := acquireTestBootstrapLock(t, lockPath)
			ok, putToWork, _ := c.runDriverSpawnAndWait(context.Background(), &bytes.Buffer{}, shedrun.DriverLLM, bootstrapLock, noopLockHeld, nil)
			_ = bootstrapLock.Release()

			if !ok || !putToWork || !starter.called {
				t.Fatalf("runDriverSpawnAndWait() = %v, %v, starter called = %v; want a spawn that put a driver to work", ok, putToWork, starter.called)
			}
			voucher, found := voucherOnDisk(t, c)
			if found != tc.wantVoucher {
				t.Fatalf("voucher present = %v; want %v", found, tc.wantVoucher)
			}
			if tc.wantVoucher && (voucher.HistoryLength != len(history) || voucher.State != string(shedengine.StateRunning)) {
				t.Errorf("voucher = %+v; want history length %d, state %q", voucher, len(history), shedengine.StateRunning)
			}
		})
	}
}

//testtiming:keep pins a live parked driver being resumed with one line, its marker removed, no handoff voucher written and no refusal recorded, without spawning; the covering tests assert the refusal and spawn paths
func TestRunDriverSpawnAndWait_LiveParkedDriverIsResumedNotSpawned(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	starter := &fakeDriverStarter{}
	sender := &fakeDriverSender{}
	c, lockPath, marker := newResumeBranchReceiver(t, starter, &fakeDriverPaneProbeFull{strandsFn: parkedStrands(true)}, sender)
	c.frictionDir = t.TempDir()
	writeTestRunState(t, c, shedengine.StateAwaiting)

	var out bytes.Buffer
	bootstrapLock := acquireTestBootstrapLock(t, lockPath)
	ok, putToWork, _ := c.runDriverSpawnAndWait(context.Background(), &out, shedrun.DriverLLM, bootstrapLock, noopLockHeld, nil)

	if !ok {
		t.Fatalf("runDriverSpawnAndWait() = false; want true (output %q)", out.String())
	}
	if !putToWork {
		t.Error("runDriverSpawnAndWait() reported no driver put to work; want the parked-driver resume to count")
	}
	if len(sender.texts) != 1 {
		t.Errorf("SendDriver calls = %d; want 1", len(sender.texts))
	}
	if _, found := voucherOnDisk(t, c); found {
		t.Error("a parked-driver resume wrote a handoff voucher")
	}
	if starter.called {
		t.Error("the starter was called on a live parked driver")
	}
	if markerExists(marker) {
		t.Error("park marker still on disk after the resume")
	}
	if out.Len() != 0 {
		t.Errorf("a refusal was recorded: %q", out.String())
	}
	_ = bootstrapLock.Release()
}

// writeTestRunState persists a status file in state st at the receiver's status path.
func writeTestRunState(t *testing.T, c *loomCLI, st shedengine.State) {
	t.Helper()
	if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: st}); err != nil {
		t.Fatalf("write status: %v", err)
	}
}

// TestRunDriverSpawnAndWait_LiveDriverWithoutParkMarker asserts that an unparked driver is left alone.
// The driver is neither removed, replaced nor sent to.
// Over a run with no status or a running run the call is a no-op that succeeds;
// over a run handed back to the driver it refuses retryably until the driver parks.
func TestRunDriverSpawnAndWait_LiveDriverWithoutParkMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	notParked := []string{"not parked yet", "lym loom start"}
	tests := []struct {
		name string
		// runState is the persisted run state; empty writes no status file.
		runState shedengine.State
		// statusBody, when set, is written verbatim as the status file instead.
		statusBody string
		// statusUnreadable puts a directory where the status file belongs, so reading it fails without a decode failure.
		statusUnreadable bool
		// wantKind and wantIn are the refusal's kind and message substrings; a nil wantIn wants a silent success.
		wantKind string
		wantIn   []string
	}{
		{name: "no status file"},
		{name: "running run is a no-op", runState: shedengine.StateRunning},
		{name: "undecodable status file is a no-op", statusBody: malformedStatusBody},
		{name: "awaiting run refuses retryably", runState: shedengine.StateAwaiting, wantKind: shedrun.StartNotParkedKind, wantIn: notParked},
		{name: "blocked run refuses retryably", runState: shedengine.StateBlocked, wantKind: shedrun.StartNotParkedKind, wantIn: notParked},
		{name: "paused run refuses retryably", runState: shedengine.StatePaused, wantKind: shedrun.StartNotParkedKind, wantIn: notParked},
		{name: "failed run refuses retryably", runState: shedengine.StateFailed, wantKind: shedrun.StartNotParkedKind, wantIn: notParked},
		{name: "unreadable status file names the failure and the retry", statusUnreadable: true, wantIn: []string{state.ErrRead.Error(), `re-run "lym loom start"`}},
	}
	// Each row runs once with a live driver strand;
	// it runs again with the test holding the real driver lock and no strand at all.
	for _, liveness := range []string{"live strand", "driver lock"} {
		driverLock := liveness == "driver lock"
		for _, tt := range tests {
			t.Run(liveness+"/"+tt.name, func(t *testing.T) {
				starter := &fakeDriverStarter{}
				sender := &fakeDriverSender{}
				probe := &fakeDriverPaneProbeFull{strandsFn: parkedStrands(true)}
				if driverLock {
					probe.strandsFn = noStrands
				}
				c, lockPath, marker := newResumeBranchReceiver(t, starter, probe, sender)
				if err := os.Remove(marker); err != nil {
					t.Fatalf("remove marker: %v", err)
				}
				if driverLock {
					driverLockPath := shedrun.DriverLock(c.location, c.runID)
					if err := os.MkdirAll(filepath.Dir(driverLockPath), 0o755); err != nil {
						t.Fatalf("mkdir driver lock dir: %v", err)
					}
					held, acquired, err := lock.TryAcquireWriteLock(driverLockPath)
					if err != nil || !acquired {
						t.Fatalf("test could not take the driver lock: acquired %t, %v", acquired, err)
					}
					t.Cleanup(func() { _ = held.Release() })
				}
				if tt.runState != "" {
					c.frictionDir = t.TempDir()
					writeTestRunState(t, c, tt.runState)
				}
				if tt.statusBody != "" {
					writeTestRunStateRaw(t, c, tt.statusBody)
				}
				if tt.statusUnreadable {
					if err := os.MkdirAll(c.shedPaths.StatusPath, 0o755); err != nil {
						t.Fatal(err)
					}
				}

				var out bytes.Buffer
				bootstrapLock := acquireTestBootstrapLock(t, lockPath)
				ok, putToWork, _ := c.runDriverSpawnAndWait(context.Background(), &out, shedrun.DriverLLM, bootstrapLock, noopLockHeld, nil)

				if len(sender.texts) != 0 || starter.called || probe.removeCalled {
					t.Errorf("sent %d line(s), starter called = %v, strand removed = %v; want none", len(sender.texts), starter.called, probe.removeCalled)
				}
				if _, found := voucherOnDisk(t, c); found {
					t.Error("the live-strand call wrote a handoff voucher")
				}
				if tt.wantIn == nil {
					if !ok || putToWork || out.Len() != 0 {
						t.Errorf("runDriverSpawnAndWait() = %v, %v, output %q; want true, false and no output", ok, putToWork, out.String())
					}
					_ = bootstrapLock.Release()
					return
				}
				if ok {
					t.Fatal("runDriverSpawnAndWait() = true; want a refusal while the driver has not parked")
				}
				var envelope struct {
					OK    bool   `json:"ok"`
					Kind  string `json:"kind"`
					Error string `json:"error"`
				}
				if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
					t.Fatalf("envelope %q: %v", out.String(), err)
				}
				if envelope.OK || envelope.Kind != tt.wantKind {
					t.Errorf("envelope = %+v; want ok=false kind=%q", envelope, tt.wantKind)
				}
				for _, want := range tt.wantIn {
					if !strings.Contains(envelope.Error, want) {
						t.Errorf("error = %q; want substring %q", envelope.Error, want)
					}
				}
				assertBootstrapLockReleased(t, lockPath)
			})
		}
	}
}

// TestRunDriverSpawnAndWait_GoArm pins the go arm.
// With nothing alive it spawns the Go driver once through the spawn seam;
// the call succeeds when the driver takes its driver lock.
// A spawn that fails refuses and releases the bootstrap lock.
func TestRunDriverSpawnAndWait_GoArm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		spawnErr error
		wantOK   bool
	}{
		{name: "nothing alive spawns once and succeeds on the driver lock", wantOK: true},
		{name: "a failing spawn refuses and releases the bootstrap lock", spawnErr: errors.New("no such binary")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, lockPath := newTestSpawnAndWaitReceiver(t, &fakeDriverStarter{}, &fakeDriverPaneProbeFull{strandsFn: noStrands})
			spawns := 0
			c.spawnGoDriver = func() (int, error) {
				spawns++
				if tt.spawnErr != nil {
					return 0, tt.spawnErr
				}
				driverLockPath := shedrun.DriverLock(c.location, c.runID)
				if err := os.MkdirAll(filepath.Dir(driverLockPath), 0o755); err != nil {
					t.Fatalf("mkdir driver lock dir: %v", err)
				}
				held, acquired, err := lock.TryAcquireWriteLock(driverLockPath)
				if err != nil || !acquired {
					t.Fatalf("the fake driver could not take the driver lock: acquired %t, %v", acquired, err)
				}
				t.Cleanup(func() { _ = held.Release() })
				return os.Getpid(), nil
			}

			var out bytes.Buffer
			bootstrapLock := acquireTestBootstrapLock(t, lockPath)
			ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &out, shedrun.DriverGo, bootstrapLock, c.driverLockHeld, nil)

			if spawns != 1 {
				t.Errorf("spawnGoDriver called %d times; want 1", spawns)
			}
			if ok != tt.wantOK {
				t.Fatalf("runDriverSpawnAndWait() = %v; want %v (output %q)", ok, tt.wantOK, out.String())
			}
			if ok {
				_ = bootstrapLock.Release()
				return
			}
			if !strings.Contains(out.String(), tt.spawnErr.Error()) {
				t.Errorf("output = %q; want it to name the spawn failure %q", out.String(), tt.spawnErr)
			}
			assertBootstrapLockReleased(t, lockPath)
		})
	}
}

//testtiming:keep pins a dead driver strand with a stale park marker removing the marker and spawning a fresh driver with no resume line sent; the covering tests neither park a marker nor assert its removal
func TestRunDriverSpawnAndWait_DeadDriverWithStaleMarkerRemovesItAndSpawns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-new", runDir: "/run/dir"}}
	sender := &fakeDriverSender{}
	c, lockPath, marker := newResumeBranchReceiver(t, starter, &fakeDriverPaneProbeFull{strandsFn: parkedStrands(false)}, sender)
	resumeReport := shedrun.ResumeReport(c.location, shedrun.ResolveRunID(c.location, c.runID))
	if err := os.WriteFile(resumeReport, []byte("\nstale-report.md\n"), 0o644); err != nil {
		t.Fatalf("write resume report: %v", err)
	}

	bootstrapLock := acquireTestBootstrapLock(t, lockPath)
	ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &bytes.Buffer{}, shedrun.DriverLLM, bootstrapLock, noopLockHeld, nil)

	if !ok {
		t.Fatal("runDriverSpawnAndWait() = false; want true")
	}
	if markerExists(marker) {
		t.Error("stale park marker survived a fresh spawn")
	}
	if markerExists(resumeReport) {
		t.Error("stale resume-report file survived a fresh spawn")
	}
	if !starter.called || len(sender.texts) != 0 {
		t.Errorf("starter called = %v, sent %d line(s); want a spawn and no send", starter.called, len(sender.texts))
	}
	_ = bootstrapLock.Release()
}

func TestRunDriverSpawnAndWait_ResumeNeverReadyRefusesAndKeepsMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	starter := &fakeDriverStarter{}
	sender := &fakeDriverSender{repeatErr: notReady()}
	c, lockPath, marker := newResumeBranchReceiver(t, starter, &fakeDriverPaneProbeFull{strandsFn: parkedStrands(true)}, sender)

	var out bytes.Buffer
	bootstrapLock := acquireTestBootstrapLock(t, lockPath)
	ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &out, shedrun.DriverLLM, bootstrapLock, noopLockHeld, nil)

	if ok {
		t.Error("runDriverSpawnAndWait() = true; want a refusal")
	}
	if !markerExists(marker) {
		t.Error("park marker was removed despite the failed resume")
	}
	if starter.called {
		t.Error("the starter was called despite a live driver")
	}
	if !strings.Contains(out.String(), "lym loom start") {
		t.Errorf("envelope %q does not name the retry", out.String())
	}
	assertBootstrapLockReleased(t, lockPath)
}

func TestRunDriverSpawnAndWait_ARefusedResumeLineCarriesItsKindAndKeepsMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		sendErr  error
		wantKind string
		wantIn   []string
	}{
		{"BusyPane", fmt.Errorf("the input box holds a draft: %w", shuttleengine.ErrSessionBusy), shedrun.StartDriverBusyKind, []string{"draft", `"lym loom start" again`}},
		{"PaneAPauseHolds", &shuttleengine.PausedError{Slug: "pair", Err: shuttleengine.ErrPaused}, shedrun.StartPausedKind, []string{"lym tender resume", `"lym loom start" again`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			starter := &fakeDriverStarter{}
			sender := &fakeDriverSender{repeatErr: tt.sendErr}
			c, lockPath, marker := newResumeBranchReceiver(t, starter, &fakeDriverPaneProbeFull{strandsFn: parkedStrands(true)}, sender)

			var out bytes.Buffer
			bootstrapLock := acquireTestBootstrapLock(t, lockPath)
			ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &out, shedrun.DriverLLM, bootstrapLock, noopLockHeld, nil)

			if ok {
				t.Error("runDriverSpawnAndWait() = true; want a refusal")
			}
			var env struct {
				Kind  string `json:"kind"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &env); err != nil {
				t.Fatalf("envelope %q: %v", out.String(), err)
			}
			if env.Kind != tt.wantKind {
				t.Errorf("kind = %q; want %q", env.Kind, tt.wantKind)
			}
			for _, want := range tt.wantIn {
				if !strings.Contains(env.Error, want) {
					t.Errorf("error %q lacks %q", env.Error, want)
				}
			}
			if !markerExists(marker) {
				t.Error("park marker was removed despite the refusal")
			}
			assertBootstrapLockReleased(t, lockPath)
		})
	}
}
