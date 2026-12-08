// gotoresume_integration_test.go drives the goto hook's drift step over a real hub pair.
// A goto onto a drift check row sets aside the judge's snapshot in the committed drift scope record.
// It does so whatever the park-mark step before it returns.

package loomcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestGotoAdmitted_SetsAsideTheJudgeSnapshotOnADriftCheckRow pins where the hook sets a judge's snapshot aside.
// A goto onto a writer row leaves it, and a goto onto Drift-Recheck sets it aside in the committed scope record.
// It sets it aside even when the park-mark step fails, and returns that step's error.
func TestGotoAdmitted_SetsAsideTheJudgeSnapshotOnADriftCheckRow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, pairHubShape)
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree() error = %v; want nil", err)
	}
	deps := driftRecordsDeps(location)
	deps.CommitWithTrailers = driftRecordsCommit(location)
	err = driftengine.WriteRecords(deps, func(scope *driftengine.ScopeRecord, _ *driftengine.JudgedRecord) error {
		scope.Scope = driftengine.ScopeFull
		scope.JudgeSession = driftengine.SessionMark{Open: true, OpenedAt: "2026-01-01T00:00:00Z", SpawnID: "judge-1"}
		return nil
	})
	if err != nil {
		t.Fatalf("WriteRecords() error = %v; want nil", err)
	}
	snapshotLost := func() bool {
		t.Helper()
		records, err := driftengine.ReadRecords(deps)
		if err != nil || records.Mismatch {
			t.Fatalf("ReadRecords() = mismatch %v, error %v; want the committed records", records.Mismatch, err)
		}
		return records.Scope.SnapshotLost
	}
	c := &loomCLI{location: location, runID: shedrun.SelfRunID, retireRuns: func() (int, error) { return 0, nil }}
	hook := c.gotoAdmitted()

	if err := hook(loomshed.NameDarnWrite); err != nil || snapshotLost() {
		t.Fatalf("hook(%s) = %v with snapshot lost %v; want nil and the snapshot kept", loomshed.NameDarnWrite, err, snapshotLost())
	}
	// A plan-ahead record that does not decode fails the park-mark step, which must not keep the snapshot.
	planAhead := loomengine.PlanAheadRecordPath(location)
	if err := os.MkdirAll(filepath.Dir(planAhead), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planAhead, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = hook(loomshed.NameDriftRecheck)
	if err == nil || !strings.Contains(err.Error(), "does not decode") || !snapshotLost() {
		t.Errorf("hook(%s) over an undecodable plan-ahead record = %v with snapshot lost %v; want the park-mark error and the snapshot set aside", loomshed.NameDriftRecheck, err, snapshotLost())
	}
}
