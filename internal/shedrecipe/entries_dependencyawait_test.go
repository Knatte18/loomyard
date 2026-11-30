// entries_dependencyawait_test.go covers how dependencyAwaitEntry refuses a phase when built.
// It also covers the aligned-tip seam it wires, over a merge record that is no longer readable.

package shedrecipe

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// dependencyAwaitTestEnv returns a filled Env with a landing env.
func dependencyAwaitTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	env.Landing = validLandingDeps(t)
	return env
}

// TestDependencyAwaitEntry covers the refusal of an unknown and of a missing phase.
func TestDependencyAwaitEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name string
		cfg  Config
		want []string
	}{
		{"UnknownPhase", Config{"phase": "during-plan"}, []string{"way forward: set it to", `"before-plan"`, `"after-plan"`}},
		{"MissingPhase", Config{}, []string{`config key "phase" is required`}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := dependencyAwaitEntry(RowIdentity{Name: "Dependency-Await"}, tt.cfg, dependencyAwaitTestEnv(t))
			for _, want := range tt.want {
				assertErrContains(t, err, want)
			}
		})
	}
}

// TestDependencyAwaitEntry_WritesTheMergeRecordAnew covers a row re-entered after its merged-tip mark.
// A merge record that is gone or does not decode is written anew, and the row settles.
func TestDependencyAwaitEntry_WritesTheMergeRecordAnew(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name string
		// damaged is the content of the merge record, which is absent when empty.
		damaged string
	}{
		{name: "AbsentRecord"},
		{name: "UndecodableRecord", damaged: "merged_tip: ["},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := dependencyAwaitTestEnv(t)
			if tt.damaged != "" {
				if err := os.WriteFile(env.Landing.MergeRecordPath, []byte(tt.damaged), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			err := loomshed.UpdatePlanAhead(env.DependencyAwait.RecordPath, env.DependencyAwait.RecordLockPath, func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
				return loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictWait, MergedTip: "tip"}, nil
			})
			if err != nil {
				t.Fatalf("seed the plan-ahead record: %v", err)
			}
			producer, err := dependencyAwaitEntry(RowIdentity{Name: "Dependency-Await"}, Config{"phase": "after-plan"}, env)
			if err != nil {
				t.Fatalf("dependencyAwaitEntry() error = %v", err)
			}

			outcome, _, err := producer.Call(context.Background())

			if err != nil || outcome != shedengine.Done {
				t.Fatalf("Call() = %v, %v; want Done", outcome, err)
			}
			got, found, err := landingshed.ReadMergeRecord(env.Landing.MergeRecordPath)
			want := landingshed.MergeRecord{ParentBranch: "fixture-parent", MergedTip: "tip", AlignedTip: "tip"}
			if err != nil || !found || !reflect.DeepEqual(got, want) {
				t.Errorf("ReadMergeRecord() = %+v, %v, %v; want %+v", got, found, err, want)
			}
		})
	}
}
