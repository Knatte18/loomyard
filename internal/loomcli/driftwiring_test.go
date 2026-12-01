// driftwiring_test.go checks the loomcli Drift seams that start the detached capture child and end drift agents' chairs.
// It also checks the records paths the judge snapshot leaves out.

package loomcli_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/loomcli"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCaptureSpawnRequest_StartsInTheAnchoredDirectory covers the directory the capture child is started in for a hub anchored at a subdirectory.
func TestCaptureSpawnRequest_StartsInTheAnchoredDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	location := &lymcwd.Location{HubPath: filepath.Join(t.TempDir(), "hub"), WorktreeName: "pair", AnchorRel: "backend"}
	request := loomcli.CaptureSpawnRequest(location, driftengine.NewPaths(location.AnchorPath()), "lym")

	if want := filepath.Join(location.HubPath, "pair", "backend"); request.AnchorDir != want {
		t.Errorf("CaptureSpawnRequest() AnchorDir = %q; want the anchored directory %q", request.AnchorDir, want)
	}
	if want := filepath.Join(location.AnchorPath(), ".lym", "gate"); request.WaitDir != want {
		t.Errorf("CaptureSpawnRequest() WaitDir = %q; want the worktree's gate wait directory %q", request.WaitDir, want)
	}
	if request.Owner != "pair" || request.Executable != "lym" {
		t.Errorf("CaptureSpawnRequest() = %+v; want owner pair and executable lym", request)
	}
}

// TestLoomRecordsDirs_HoldTheUsageDirectoryUnderTheAnchor covers the usage records of a run's sessions, which the judge snapshot must leave out at the path they have on the records checkout.
func TestLoomRecordsDirs_HoldTheUsageDirectoryUnderTheAnchor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		anchorRel string
		want      string
	}{
		{"AnchoredAtTheRoot", ".", "_lym/usage"},
		{"AnchoredAtASubdirectory", "src/backend", "src/backend/_lym/usage"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			location := &lymcwd.Location{HubPath: filepath.Join(t.TempDir(), "hub"), WorktreeName: "pair", AnchorRel: tt.anchorRel}

			if got := loomcli.LoomRecordsDirs(location, "run1"); !slices.Contains(got, tt.want) {
				t.Errorf("LoomRecordsDirs() = %v; want it to hold %q", got, tt.want)
			}
		})
	}
}

// TestDriftDeps_CarryTheDecisionRecord covers the decision record path the judge snapshot copies.
// The run's agent tables name that path.
//
//testtiming:keep pins that driftDeps copies the agent tables' decision record path into Deps.DecisionRecord, which TestDriftDeps_RunWhereTheStepsDirResolves never asserts
func TestDriftDeps_CarryTheDecisionRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	location := &lymcwd.Location{HubPath: filepath.Join(t.TempDir(), "hub"), WorktreeName: "pair", AnchorRel: "."}
	record := filepath.Join(location.HubPath, "pair", "_lym", "discussion", "decision-record.md")

	deps := loomcli.DriftDepsWithDecisionRecord(location, "status.json", "status.lock", record)

	if deps.DecisionRecord != record {
		t.Errorf("DriftDeps() DecisionRecord = %q; want %q", deps.DecisionRecord, record)
	}
}

// TestDriftDeps_BuildTheJudgesParentSeat covers the seat the judge asks the run's parent through.
// Its ask files sit under the task's anchor, where `parent-review answer` resolves them, and it names the run's slug.
// It also posts and resolves through the run's routing.
func TestDriftDeps_BuildTheJudgesParentSeat(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	location := &lymcwd.Location{HubPath: filepath.Join(t.TempDir(), "hub"), WorktreeName: "pair", AnchorRel: "backend"}

	seat := loomcli.DriftDepsAt(location, "status.json", "status.lock").JudgeParent

	if seat == nil {
		t.Fatal("DriftDeps() JudgeParent = nil; want the judge's parent seat")
	}
	if want := burlerengine.ParentReviewFilesOf(location.AnchorPath()); seat.Files != want {
		t.Errorf("JudgeParent.Files = %+v; want %+v", seat.Files, want)
	}
	if seat.Slug != "pair" || seat.Resolve == nil || seat.Post == nil {
		t.Errorf("JudgeParent = slug %q, Resolve set %v, Post set %v; want slug %q with both seams set", seat.Slug, seat.Resolve != nil, seat.Post != nil, "pair")
	}
}

// TestStrandRoleStopper_StopsOnlyTheToldRoles covers which strands of reed's table the seam ends.
// It ends only a live or present own-window strand of exactly a told role.
// It leaves alone other roles, numbered forms, dead strands and retiring ones.
// A failing table read or stop passes through.
func TestStrandRoleStopper_StopsOnlyTheToldRoles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	strand := func(guid, role string, live, retiring bool) reedengine.StrandStatus {
		return reedengine.StrandStatus{GUID: guid, Name: "hub:slug:" + role, Live: live, Retiring: retiring}
	}
	// shellOnly is an own-window chair of a told role whose engine exited: its pane is present and not live.
	shellOnly := strand("s1", "drift-verify", false, false)
	shellOnly.OwnWindow, shellOnly.Present = true, true
	statusErr := errors.New("reed down")
	stopErr := errors.New("tmux gone")
	roles := []string{"drift-baseline", "drift-verify"}

	tests := []struct {
		name      string
		strands   []reedengine.StrandStatus
		statusErr error
		stopErr   error
		wantStops []string
		wantErr   error
	}{
		{name: "EveryLiveChairOfAToldRoleIsStopped", strands: []reedengine.StrandStatus{strand("b1", "drift-baseline", true, false), strand("v1", "drift-verify", true, false)}, wantStops: []string{"b1", "v1"}},
		{name: "AChairOfAnotherRoleOrANumberedFormIsLeftAlone", strands: []reedengine.StrandStatus{strand("e1", "drift-expect", true, false), strand("j1", "drift-judge", true, false), strand("n1", "drift-verify-2", true, false)}},
		{name: "ADeadOrRetiringChairIsLeftAlone", strands: []reedengine.StrandStatus{strand("d1", "drift-verify", false, false), strand("r1", "drift-verify", true, true)}},
		{name: "APresentShellOnlyOwnWindowChairIsStopped", strands: []reedengine.StrandStatus{shellOnly}, wantStops: []string{"s1"}},
		{name: "ATableReadFailureIsPassedThrough", statusErr: statusErr, wantErr: statusErr},
		{name: "AStopFailureEndsThePass", strands: []reedengine.StrandStatus{strand("b1", "drift-baseline", true, false), strand("v1", "drift-verify", true, false)}, stopErr: stopErr, wantStops: []string{"b1"}, wantErr: stopErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var gotStops []string
			stopper := loomcli.StrandRoleStopper(
				func() (reedengine.StatusResult, error) {
					return reedengine.StatusResult{Strands: tt.strands}, tt.statusErr
				},
				func(guid string) error {
					gotStops = append(gotStops, guid)
					return tt.stopErr
				},
			)

			err := stopper(roles)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("stopper() error = %v; want %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(gotStops, tt.wantStops) {
				t.Errorf("stopped = %v; want %v", gotStops, tt.wantStops)
			}
		})
	}
}
