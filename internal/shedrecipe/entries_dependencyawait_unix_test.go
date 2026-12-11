//go:build !windows

// entries_dependencyawait_unix_test.go covers an unreadable merge record; Windows does not enforce mode bits.

package shedrecipe

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDependencyAwaitEntry_KeepsAnUnreadableMergeRecord re-enters a row after its merged-tip mark.
// The merge record exists but cannot be read.
// The row fails with the read error and leaves the record as it was, its task base included.
func TestDependencyAwaitEntry_KeepsAnUnreadableMergeRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("needs a non-root user: root reads a file whatever its mode")
	}
	env := dependencyAwaitTestEnv(t)
	recordPath := env.Landing.MergeRecordPath
	sound := landingshed.MergeRecord{ParentBranch: "fixture-parent", MergedTip: "old-tip", TaskBase: "task-base"}
	if err := landingshed.WriteMergeRecord(recordPath, sound); err != nil {
		t.Fatal(err)
	}
	err := loomshed.UpdatePlanAhead(env.DependencyAwait.RecordPath, env.DependencyAwait.RecordLockPath, func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
		return loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictWait, MergedTip: "tip"}, nil
	})
	if err != nil {
		t.Fatalf("seed the plan-ahead record: %v", err)
	}
	producer, err := dependencyAwaitEntry(RowIdentity{Name: "Ahead-Await"}, Config{"phase": "before-plan"}, env)
	if err != nil {
		t.Fatalf("dependencyAwaitEntry() error = %v", err)
	}
	permkit.Chmod(t, recordPath, 0)

	outcome, _, err := producer.Call(context.Background())

	if err == nil {
		t.Errorf("Call() = %v, nil; want the merge record's read error", outcome)
	}
	if err := os.Chmod(recordPath, 0o644); err != nil {
		t.Fatal(err)
	}
	got, found, err := landingshed.ReadMergeRecord(recordPath)
	if err != nil || !found || !reflect.DeepEqual(got, sound) {
		t.Errorf("ReadMergeRecord() = %+v, %v, %v; want %+v", got, found, err, sound)
	}
}
