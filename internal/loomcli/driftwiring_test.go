// driftwiring_test.go checks the records paths the judge snapshot leaves out,
// and the decision record and parent seat the Drift seams carry.

package loomcli_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/loomcli"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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

//testtiming:keep pins that driftDeps copies the agent tables' decision record path into Deps.DecisionRecord, which no other test asserts
func TestDriftDeps_CarryTheRecordAndTheJudgesParentSeat(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rooted := &lymcwd.Location{HubPath: filepath.Join(t.TempDir(), "hub"), WorktreeName: "pair", AnchorRel: "."}
	record := filepath.Join(rooted.HubPath, "pair", "_lym", "discussion", "decision-record.md")
	// The judge snapshot copies the decision record from the path the run's agent tables name.
	if deps := loomcli.DriftDepsWithDecisionRecord(rooted, "status.json", "status.lock", record); deps.DecisionRecord != record {
		t.Errorf("DriftDeps() DecisionRecord = %q; want %q", deps.DecisionRecord, record)
	}

	location := &lymcwd.Location{HubPath: filepath.Join(t.TempDir(), "hub"), WorktreeName: "pair", AnchorRel: "backend"}

	// The judge asks the run's parent through this seat, which posts and resolves through the run's routing.
	seat := loomcli.DriftDepsAt(location, "status.json", "status.lock").JudgeParent

	if seat == nil {
		t.Fatal("DriftDeps() JudgeParent = nil; want the judge's parent seat")
	}
	// The seat's ask files sit under the task's anchor, where `parent-review answer` resolves them.
	if want := burlerengine.ParentReviewFilesOf(location.AnchorPath()); seat.Files != want {
		t.Errorf("JudgeParent.Files = %+v; want %+v", seat.Files, want)
	}
	if seat.Slug != "pair" || seat.Resolve == nil || seat.Post == nil {
		t.Errorf("JudgeParent = slug %q, Resolve set %v, Post set %v; want slug %q with both seams set", seat.Slug, seat.Resolve != nil, seat.Post != nil, "pair")
	}
}
