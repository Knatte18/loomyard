// start_midmerge_test.go pins the mid-merge check in runDriverSpawnAndWait.
// It refuses a spawn over an unfinished merge, and it lets a clean pair proceed.
// Fakes only, no git.

package loomcli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// ownLeftoverState is a fabric merge-in of main that counts as the own leftover of a row that merges the parent.
var ownLeftoverState = fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Verb: fabriclayout.MergeVerbMergeIn, Source: "main", Conflicts: []string{"a.go"}}

// parentBranchSeam answers the recorded parent branch main, or the failure err when it is non-nil.
func parentBranchSeam(err error) func(*lymcwd.Location) (string, error) {
	return func(*lymcwd.Location) (string, error) {
		if err != nil {
			return "", err
		}
		return "main", nil
	}
}

// writePlanAheadFixture stores record as c's plan-ahead record; a nil record writes none.
func writePlanAheadFixture(t *testing.T, c *loomCLI, record *loomshed.PlanAheadRecord) {
	t.Helper()
	if record == nil {
		return
	}
	err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(c.location), loomengine.PlanAheadRecordLockPath(c.location),
		func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) { return *record, nil })
	if err != nil {
		t.Fatalf("write plan-ahead record: %v", err)
	}
}

// malformedStatusBody is a status file that does not parse.
const malformedStatusBody = `{not json`

// fakeMidMerge records its calls and answers a canned state or error.
type fakeMidMerge struct {
	calls int
	state fabriclayout.MidMergeState
	err   error
}

// probe counts the call and returns the canned state and error.
func (f *fakeMidMerge) probe(*lymcwd.Location) (fabriclayout.MidMergeState, error) {
	f.calls++
	return f.state, f.err
}

// midMergeEnvelope is a decoded JSON envelope with the fields of a mid-merge refusal.
// Conflicts is nil when the envelope has no conflicts list.
type midMergeEnvelope struct {
	OK        bool      `json:"ok"`
	Error     string    `json:"error"`
	Kind      string    `json:"kind"`
	Conflicts *[]string `json:"conflicts"`
}

// decodeMidMergeEnvelope returns the envelope parsed from out.
func decodeMidMergeEnvelope(t *testing.T, out string) midMergeEnvelope {
	t.Helper()
	var env midMergeEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", out, err)
	}
	return env
}

// assertMergeRefusal asserts out is a merge_in_progress refusal carrying want as its conflicts list.
func assertMergeRefusal(t *testing.T, out string, want []string) midMergeEnvelope {
	t.Helper()
	env := decodeMidMergeEnvelope(t, out)
	if env.OK {
		t.Fatalf("envelope ok = true; want a refusal (%q)", out)
	}
	if env.Kind != shedrun.StartMergeInProgressKind {
		t.Errorf("kind = %q; want %q", env.Kind, shedrun.StartMergeInProgressKind)
	}
	if env.Conflicts == nil {
		t.Fatalf("conflicts missing from %q", out)
	}
	if strings.Join(*env.Conflicts, "|") != strings.Join(want, "|") {
		t.Errorf("conflicts = %v; want %v", *env.Conflicts, want)
	}
	return env
}

func TestRunDriverSpawnAndWait_MidMerge_Refusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	fabricMsg := []string{"lym fabric merge-stage", "lym fabric merge --continue", "lym fabric merge --abort", "a session lym refuses the verb from reports status: FAILED and the orch runs it"}
	tests := []struct {
		name  string
		state fabriclayout.MidMergeState
		// probe, when set, replaces the fake probe answering state.
		probe func(*lymcwd.Location) (fabriclayout.MidMergeState, error)
		// wantPlainError wants a refusal of another kind than merge_in_progress, carrying no conflicts.
		wantPlainError bool
		want           []string
		wantIn         []string
		wantNotIn      []string
		// staleMark writes a park marker before the call, which a refusal must leave on disk.
		staleMark bool
		// producer is the row the persisted status names as current;
		// empty leaves it unset.
		producer string
		// planAhead, when set, is written as the plan-ahead record.
		planAhead *loomshed.PlanAheadRecord
		// parentErr makes the recorded-parent-branch seam fail.
		// A refusal that is still a merge_in_progress one pins that the guard never read the seam.
		parentErr error
		// statusBody, when set, is written verbatim as the status file instead of one naming producer.
		statusBody string
		// noStatus writes no status file, and runState replaces the running state of the one written.
		noStatus bool
		runState shedengine.State
		// statusUnreadable puts a directory where the status file belongs, so reading it fails without a decode failure.
		statusUnreadable bool
	}{
		{name: "fabric-parked with conflicts", state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Conflicts: []string{"a.go", "b/c.go"}}, want: []string{"a.go", "b/c.go"}, wantIn: fabricMsg},
		{name: "parked with no conflicts left", state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked}, want: []string{}, wantIn: fabricMsg},
		{name: "foreign", state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeForeign, Conflicts: []string{"x"}}, want: []string{"x"}, wantIn: []string{"git"}, wantNotIn: []string{"merge-stage"}},
		{name: "stale marker kept", state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Conflicts: []string{"a"}}, want: []string{"a"}, wantIn: fabricMsg, staleMark: true},
		{name: "parked parent merge-in at a row that merges no parent", state: ownLeftoverState, want: []string{"a.go"}, wantIn: fabricMsg, producer: loomshed.NamePlanBouncer, parentErr: errors.New("origin record unreadable")},
		{name: "parked merge verb at Finalize", state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Verb: "merge", Source: "main", Conflicts: []string{"a.go"}}, want: []string{"a.go"}, wantIn: fabricMsg, producer: loomshed.NameFinalize, parentErr: errors.New("origin record unreadable")},
		{name: "merge-in of another source at Finalize", state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Verb: fabriclayout.MergeVerbMergeIn, Source: "other", Conflicts: []string{"a.go"}}, want: []string{"a.go"}, wantIn: fabricMsg, producer: loomshed.NameFinalize},
		{name: "foreign state at Finalize", state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeForeign, Conflicts: []string{"x"}}, want: []string{"x"}, wantIn: []string{"git"}, wantNotIn: []string{"merge-stage"}, producer: loomshed.NameFinalize, parentErr: errors.New("origin record unreadable")},
		{name: "parent merge-in at Dependency-Await after its merge", state: ownLeftoverState, want: []string{"a.go"}, wantIn: fabricMsg, producer: loomshed.NameDependencyAwait,
			planAhead: &loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictWait, MergedTip: "abc"}},
		{name: "own leftover under an undecodable status file", state: ownLeftoverState, want: []string{"a.go"}, wantIn: fabricMsg, statusBody: malformedStatusBody, parentErr: errors.New("origin record unreadable")},
		{name: "probe error names the failure and the retry", probe: (&fakeMidMerge{err: errors.New("boom")}).probe, wantPlainError: true, noStatus: true,
			wantIn: []string{"boom", `re-run "lym loom start"`}},
		{name: "real probe on a non-pair", probe: fabricengine.MidMerge, wantPlainError: true, noStatus: true},
		{name: "unreadable parent branch at Finalize names the failure and the way forward", state: ownLeftoverState, wantPlainError: true,
			runState: shedengine.StateBlocked, producer: loomshed.NameFinalize, parentErr: errors.New("origin boom"),
			wantIn: []string{"origin boom", `"lym loom start --parent <branch>"`, `re-run "lym loom start"`}},
		{name: "unreadable status file names the failure and the retry", state: ownLeftoverState, wantPlainError: true, noStatus: true, statusUnreadable: true,
			wantIn: []string{state.ErrRead.Error(), `re-run "lym loom start"`}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, lockPath := newDriverReceiver(t)
			spawns := countDriverSpawns(c)
			if !tc.noStatus {
				c.frictionDir = t.TempDir()
				writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: cmp.Or(tc.runState, shedengine.StateRunning), CurrentProducer: tc.producer})
			}
			if tc.statusBody != "" {
				writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, tc.statusBody)
			}
			if tc.statusUnreadable {
				if err := os.MkdirAll(c.shedPaths.StatusPath, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			marker := shedrun.ParkMarker(c.location, shedrun.ResolveRunID(c.location, c.runID))
			if tc.staleMark {
				writeConfigFile(t, marker, "")
			}
			c.midMerge = (&fakeMidMerge{state: tc.state}).probe
			if tc.probe != nil {
				c.midMerge = tc.probe
			}
			c.recordedParentBranch = parentBranchSeam(tc.parentErr)
			writePlanAheadFixture(t, c, tc.planAhead)

			var out bytes.Buffer
			bl := acquireTestBootstrapLock(t, lockPath)
			ok, _, _ := c.runDriverSpawnAndWait(context.Background(), &out, bl, driverLockTaken, nil)

			if ok {
				t.Fatalf("runDriverSpawnAndWait() = true; want a refusal")
			}
			var env midMergeEnvelope
			if tc.wantPlainError {
				if env = decodeMidMergeEnvelope(t, out.String()); env.OK || env.Kind == shedrun.StartMergeInProgressKind {
					t.Errorf("envelope = %+v; want a plain error", env)
				}
			} else {
				env = assertMergeRefusal(t, out.String(), tc.want)
			}
			if tc.want != nil && len(tc.want) == 0 && !strings.Contains(out.String(), `"conflicts":[]`) {
				t.Errorf("raw envelope %q lacks an empty conflicts list", out.String())
			}
			for _, s := range tc.wantIn {
				if !strings.Contains(env.Error, s) {
					t.Errorf("message %q lacks %q", env.Error, s)
				}
			}
			for _, s := range tc.wantNotIn {
				if strings.Contains(env.Error, s) {
					t.Errorf("message %q contains %q", env.Error, s)
				}
			}
			if *spawns != 0 {
				t.Errorf("driver spawns = %d; want none", *spawns)
			}
			if _, found := voucherOnDisk(t, c); found {
				t.Error("a merge refusal wrote a handoff voucher")
			}
			if tc.staleMark && !markerExists(marker) {
				t.Error("park marker removed by a refusal")
			}
			assertBootstrapLockReleased(t, lockPath)
		})
	}
}

//testtiming:keep pins the mid-merge probe running exactly once on a clean pair before the driver is spawned; its covering test uses a probe that counts nothing
func TestRunDriverSpawnAndWait_MidMerge_CleanPairProceeds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		state fabriclayout.MidMergeState
		// runState and producer are the persisted status;
		// an empty runState writes no status file.
		runState shedengine.State
		producer string
		// statusBody, when set, is written verbatim as the status file instead.
		statusBody string
		// planAhead, when set, is written as the plan-ahead record.
		planAhead *loomshed.PlanAheadRecord
	}{
		{name: "clean pair", state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeNone}},
		{name: "clean pair with a malformed status file", state: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeNone}, statusBody: malformedStatusBody},
		{name: "own leftover at Finalize on a halted run", state: ownLeftoverState, runState: shedengine.StateBlocked, producer: loomshed.NameFinalize},
		{name: "own leftover at Finalize on a running run with a dead driver", state: ownLeftoverState, runState: shedengine.StateRunning, producer: loomshed.NameFinalize},
		{name: "own leftover at Ahead-Await on a running run with a dead driver", state: ownLeftoverState, runState: shedengine.StateRunning, producer: loomshed.NameAheadAwait,
			planAhead: &loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictWait}},
		{name: "own leftover at Dependency-Await on a running run with a dead driver", state: ownLeftoverState, runState: shedengine.StateRunning, producer: loomshed.NameDependencyAwait,
			planAhead: &loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictWait}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, lockPath := newDriverReceiver(t)
			spawns := countDriverSpawns(c)
			fake := &fakeMidMerge{state: tt.state}
			c.midMerge = fake.probe
			c.recordedParentBranch = parentBranchSeam(nil)
			writePlanAheadFixture(t, c, tt.planAhead)
			if tt.runState != "" {
				writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: tt.runState, CurrentProducer: tt.producer})
			}
			if tt.statusBody != "" {
				writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, tt.statusBody)
			}

			bl := acquireTestBootstrapLock(t, lockPath)
			c.runDriverSpawnAndWait(context.Background(), &bytes.Buffer{}, bl, driverLockTaken, nil)

			if fake.calls != 1 {
				t.Errorf("probe calls = %d; want 1", fake.calls)
			}
			if *spawns != 1 {
				t.Errorf("driver spawns = %d; want 1", *spawns)
			}
			_ = bl.Release()
		})
	}
}
