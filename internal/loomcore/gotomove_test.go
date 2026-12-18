// gotomove_test.go covers what a written goto does once it moved a run, and the refusals of its after-move steps.

package loomcore_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestGotoRows pins which goto targets set aside the drift judge's snapshot or settle a merged plan-ahead record,
// and the refusal of each step that fails with the move already written.
func TestGotoRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	rows := loomcore.GotoRows{DriftVerify: "Drift-Verify", DriftRecheck: "Drift-Recheck", PlanWrite: "Plan-Write", AheadCheck: "Ahead-Check"}

	for _, tt := range []struct {
		target                         string
		wantReopens, wantSettlesMerged bool
	}{
		{"Drift-Verify", true, false},
		{"Drift-Recheck", true, false},
		{"Plan-Write", false, true},
		{"Code-Write", false, false},
	} {
		if got := rows.ReopensJudgeWindow(tt.target); got != tt.wantReopens {
			t.Errorf("ReopensJudgeWindow(%s) = %v; want %v", tt.target, got, tt.wantReopens)
		}
		if got := rows.SettlesMergedRecord(tt.target); got != tt.wantSettlesMerged {
			t.Errorf("SettlesMergedRecord(%s) = %v; want %v", tt.target, got, tt.wantSettlesMerged)
		}
	}

	cause := errors.New("boom")
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{
			name: "DriftRecordsThatDifferAreRestoredAtAHaltFirst",
			err:  rows.JudgeWindowRefusal("Drift-Verify", cause, true),
			want: `loom: the goto moved the run to Drift-Verify, but boom; way forward: run "lym loom resume", whose pass halts on the differing records, then "lym drift amend <slug> --restore" at that halt, then "lym loom goto --to Drift-Verify" again`,
		},
		{
			name: "AnyOtherJudgeWindowFailureTakesTheSameGoto",
			err:  rows.JudgeWindowRefusal("Drift-Recheck", cause, false),
			want: `loom: the goto moved the run to Drift-Recheck, but the drift judge's snapshot could not be set aside: boom; way forward: run "lym loom goto --to Drift-Recheck" again, which sets it aside so the row's next pass takes a fresh one`,
		},
		{
			name: "AnUndecodablePlanAheadRecordIsRemoved",
			err:  rows.ParkClearRefusal("Plan-Write", "/w/_lym/plan-ahead.json", cause, true),
			want: `loom: the goto moved the run to Plan-Write, but its park mark could not be cleared: the plan-ahead record /w/_lym/plan-ahead.json does not decode, in the working tree or at its last commit: boom; way forward: remove /w/_lym/plan-ahead.json, commit the removal with "lym fabric commit" in the task worktree, then run "lym loom goto --to Ahead-Check", which moves the paused run so Ahead-Check judges its dependencies afresh`,
		},
		{
			name: "AnyOtherParkClearFailureTakesTheSameGoto",
			err:  rows.ParkClearRefusal("Dependency-Await", "/w/_lym/plan-ahead.json", cause, false),
			want: `loom: the goto moved the run to Dependency-Await, but its park mark could not be cleared: boom; way forward: run "lym loom goto --to Dependency-Await" again, which moves the paused run and clears the mark`,
		},
	} {
		if tt.err.Error() != tt.want || !errors.Is(tt.err, cause) {
			t.Errorf("%s: error = %q; want %q wrapping the cause", tt.name, tt.err, tt.want)
		}
	}
}
