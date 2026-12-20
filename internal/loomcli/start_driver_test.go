package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestStartLLMDriverArm drives the llm arm through the two seams with a fake starter and probe.
//
//testtiming:keep pins the llm arm composing the started spec and addressing the run by slug, rendering the prompt for the engine the starter resolves, and naming the driver key on a requirements refusal; the covering tests drive the arm through the whole bootstrap without asserting the spec
func TestStartLLMDriverArm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// With no corpse to remove (driverStrandNone), the started spec carries the composed prompt:
	// the report path and the driver strand's own name.
	// The literal "self" never reaches the prompt.
	// The arm resolves it to the worktree slug for both the prompt and the report path.
	t.Run("no corpse composes the spec, addresses the run by slug and starts", func(t *testing.T) {
		starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-new", runDir: "/run/dir"}}
		probe := &fakeDriverPaneProbe{}
		c, _ := newDriverReceiver(t, starter, probe)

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
		c, _ := newDriverReceiver(t, starter, &fakeDriverPaneProbe{})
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

	// The refusal comes from shuttle's Start over an engine that meets no requirement, before any pane exists.
	// The message names the loom.driver key in place of the generic way forward.
	t.Run("a requirements refusal names the driver key and adds no strand", func(t *testing.T) {
		reed := &shuttlefake.Reed{}
		root := t.TempDir()
		runner := shuttleengine.NewRunner(reed, shuttlefake.EngineSet(&shuttlefake.Engine{}), root, root, shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
		c, _ := newDriverReceiver(t, runnerDriverStarter{runner: runner}, &fakeDriverPaneProbe{})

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
			probe := &fakeDriverPaneProbe{strandsFn: strands, removeErr: tt.removeErr}
			c, bootstrapLockPath := newDriverReceiver(t, starter, probe)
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

// parkedStrands answers a table holding one driver strand, live or dead.
func parkedStrands(live bool) func() ([]reedengine.StrandStatus, error) {
	return func() ([]reedengine.StrandStatus, error) {
		return []reedengine.StrandStatus{{GUID: "g-drv", Name: driverStrandDisplayName, Live: live}}, nil
	}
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

// TestRunDriverSpawnAndWait_LLMArmPutsADriverToWork pins the llm arm's paths that put a driver to work.
// A retiring or dead driver strand is removed by guid before a fresh driver starts, rather than adopted,
// and a spawn removes a stale park marker and resume report.
// A live parked driver is resumed with one line, its marker removed, with no spawn and no handoff voucher.
// A spawn with Tier 2 on vouches for the resume, replacing an earlier voucher, and with Tier 2 off writes none.
// No path consults the go arm's run-lock handshake;
// a refactor that unifies the arms would reintroduce the race the handshake avoids.
//
//testtiming:keep pins the llm arm never consulting the run-lock handshake, a live parked driver resumed without a spawn or voucher, and a dead strand's stale park marker removed before a fresh spawn; the covering tests assert the refusal paths
func TestRunDriverSpawnAndWait_LLMArmPutsADriverToWork(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	retiring := func() ([]reedengine.StrandStatus, error) {
		return []reedengine.StrandStatus{{GUID: "g-retiring", Name: driverStrandDisplayName, PaneID: "%0", Live: true, Retiring: true}}, nil
	}
	running := shedengine.Status{State: shedengine.StateRunning, History: []shedengine.HistoryEntry{{Producer: "plan"}, {Producer: "implement"}}}
	tests := []struct {
		name    string
		strands func() ([]reedengine.StrandStatus, error)
		// tierTwoOn sets a friction directory, and priorVouch records an earlier voucher before the call.
		tierTwoOn, priorVouch bool
		// status, when set, is the persisted run status.
		status *shedengine.Status
		// marker and resumeReport leave the park marker and a stale resume-report file on disk.
		marker, resumeReport bool
		wantRemoveGUID       string
		// wantOrder is the strand removals, driver starts and resume lines in call order.
		wantOrder []string
		// wantVoucher wants a voucher of the running status's history length.
		wantVoucher bool
	}{
		{name: "a live retiring driver is removed then replaced", strands: retiring, wantRemoveGUID: "g-retiring", wantOrder: []string{"remove", "start"}},
		{name: "nothing alive starts a driver", strands: noStrands, wantOrder: []string{"start"}},
		{name: "tier 2 on writes the voucher", strands: noStrands, tierTwoOn: true, status: &running, wantOrder: []string{"start"}, wantVoucher: true},
		{name: "tier 2 on replaces an earlier voucher", strands: noStrands, tierTwoOn: true, priorVouch: true, status: &running, wantOrder: []string{"start"}, wantVoucher: true},
		{name: "tier 2 off writes none", strands: noStrands, status: &running, wantOrder: []string{"start"}},
		{name: "a live parked driver is resumed, not spawned", strands: parkedStrands(true), tierTwoOn: true, status: &shedengine.Status{State: shedengine.StateAwaiting}, marker: true,
			wantOrder: []string{"wake"}},
		{name: "a dead driver with a stale marker is removed and replaced", strands: parkedStrands(false), marker: true, resumeReport: true,
			wantRemoveGUID: "g-drv", wantOrder: []string{"remove", "start"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var order []string
			probe := &fakeDriverPaneProbe{strandsFn: tt.strands, order: &order}
			starter := &fakeDriverStarter{handle: stubDriverHandle{guid: "g-new", runDir: "/run/dir"}}
			c, lockPath := newDriverReceiver(t, orderingStarter{starter: starter, order: &order}, probe)
			c.driverSender = &fakeDriverSender{events: &order}
			if tt.tierTwoOn {
				c.frictionDir = t.TempDir()
			}
			if tt.status != nil {
				writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, *tt.status)
			}
			if tt.priorVouch {
				recordHandoffVoucher(loomengine.LoomHandoffVoucher(c.location), loomengine.LoomHandoffVoucherLock(c.location), 99, shedengine.StateFailed)
			}
			var stale []string
			if tt.marker {
				stale = append(stale, putParkMarker(t, c))
			}
			if tt.resumeReport {
				resumeReport := shedrun.ResumeReport(c.location, shedrun.ResolveRunID(c.location, c.runID))
				if err := os.WriteFile(resumeReport, []byte("\nstale-report.md\n"), 0o644); err != nil {
					t.Fatalf("write resume report: %v", err)
				}
				stale = append(stale, resumeReport)
			}
			lockHeldCalls := 0
			countingLockHeld := func() (bool, error) {
				lockHeldCalls++
				return true, nil
			}

			var out bytes.Buffer
			bootstrapLock := acquireTestBootstrapLock(t, lockPath)
			ok, putToWork, _ := c.runDriverSpawnAndWait(context.Background(), &out, shedrun.DriverLLM, bootstrapLock, countingLockHeld, nil)
			_ = bootstrapLock.Release()

			if !ok || !putToWork || out.Len() != 0 {
				t.Fatalf("runDriverSpawnAndWait() = %v, %v, output %q; want a driver put to work and no output", ok, putToWork, out.String())
			}
			if lockHeldCalls != 0 {
				t.Errorf("the go arm's lockHeld seam was consulted %d time(s) on the llm arm; want 0", lockHeldCalls)
			}
			if !slices.Equal(order, tt.wantOrder) {
				t.Errorf("call order = %v; want %v", order, tt.wantOrder)
			}
			if probe.removeGUID != tt.wantRemoveGUID {
				t.Errorf("RemoveDriverStrand called with guid %q; want %q", probe.removeGUID, tt.wantRemoveGUID)
			}
			voucher, found := voucherOnDisk(t, c)
			if found != tt.wantVoucher {
				t.Fatalf("voucher present = %v; want %v", found, tt.wantVoucher)
			}
			if tt.wantVoucher && (voucher.HistoryLength != len(running.History) || voucher.State != string(shedengine.StateRunning)) {
				t.Errorf("voucher = %+v; want history length %d, state %q", voucher, len(running.History), shedengine.StateRunning)
			}
			for _, path := range stale {
				if markerExists(path) {
					t.Errorf("%s still on disk after the driver was put to work", path)
				}
			}
		})
	}
}

// TestRunDriverSpawnAndWait_LiveDriverWithoutParkMarker asserts that an unparked driver is left alone.
// The driver is neither removed, replaced nor sent to, and the worktree is never probed for an unfinished merge.
// Over a run with no status or a running run the call is a no-op that succeeds;
// over a run handed back to the driver it refuses retryably until the driver parks.
//
//testtiming:keep pins a live working driver, running or halted at hand-back, never reaching the mid-merge probe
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
				probe := &fakeDriverPaneProbe{strandsFn: parkedStrands(true)}
				if driverLock {
					probe.strandsFn = noStrands
				}
				c, lockPath := newDriverReceiver(t, starter, probe)
				c.driverSender = sender
				midMerge := &fakeMidMerge{state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked}}
				c.midMerge = midMerge.probe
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
					writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: tt.runState})
				}
				if tt.statusBody != "" {
					writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, tt.statusBody)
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
				if midMerge.calls != 0 {
					t.Errorf("mid-merge probe calls = %d; want 0", midMerge.calls)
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

// TestRunDriverSpawnAndWait_GoArm pins the go arm, which the go and the empty driver values both take.
// With nothing alive it spawns the Go driver once through the spawn seam;
// the call succeeds when the driver takes its driver lock.
// A spawn that fails refuses and releases the bootstrap lock.
//
//testtiming:keep pins the go and empty driver values selecting the detached-spawn arm
func TestRunDriverSpawnAndWait_GoArm(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		driver   string
		spawnErr error
		wantOK   bool
	}{
		{name: "nothing alive spawns once and succeeds on the driver lock", driver: shedrun.DriverGo, wantOK: true},
		{name: "an empty driver takes the go arm", driver: "", wantOK: true},
		{name: "a failing spawn refuses and releases the bootstrap lock", driver: shedrun.DriverGo, spawnErr: errors.New("no such binary")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, lockPath := newDriverReceiver(t, &fakeDriverStarter{}, &fakeDriverPaneProbe{strandsFn: noStrands})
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
			ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &out, tt.driver, bootstrapLock, c.driverLockHeld, nil)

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

// TestRunDriverSpawnAndWait_ARefusedResumeLineKeepsTheMarker pins a live parked driver whose resume line is refused.
// The call refuses, starts no driver, keeps the park marker and releases the bootstrap lock.
// A busy pane and a pause holding the pane carry their own kinds, and each refusal names its way forward.
func TestRunDriverSpawnAndWait_ARefusedResumeLineKeepsTheMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		sendErr  error
		wantKind string
		wantIn   []string
	}{
		{"NeverReadyPane", notReady(), "", []string{"lym loom start"}},
		{"BusyPane", fmt.Errorf("the input box holds a draft: %w", shuttleengine.ErrSessionBusy), shedrun.StartDriverBusyKind, []string{"draft", `"lym loom start" again`}},
		{"PaneAPauseHolds", &shuttleengine.PausedError{Slug: "pair", Err: shuttleengine.ErrPaused}, shedrun.StartPausedKind, []string{"lym tender resume", `"lym loom start" again`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			starter := &fakeDriverStarter{}
			c, lockPath := newDriverReceiver(t, starter, &fakeDriverPaneProbe{strandsFn: parkedStrands(true)})
			c.driverSender = &fakeDriverSender{repeatErr: tt.sendErr}
			marker := putParkMarker(t, c)

			var out bytes.Buffer
			bootstrapLock := acquireTestBootstrapLock(t, lockPath)
			ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &out, shedrun.DriverLLM, bootstrapLock, noopLockHeld, nil)

			if ok {
				t.Error("runDriverSpawnAndWait() = true; want a refusal")
			}
			if starter.called {
				t.Error("the starter was called despite a live driver")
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
