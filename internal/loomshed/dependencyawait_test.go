// dependencyawait_test.go covers the DependencyAwait producer over a temp directory and fake seams.
// It also covers the plan-ahead record's parser.

package loomshed

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// awaitCommit is what the CommitRecord fake saw at one call.
// The record fields are the working record's at that moment; the counts are the other seams' calls made so far.
type awaitCommit struct {
	message         string
	parked          string
	mergedTip       string
	merged          bool
	settled         bool
	mergeCalls      int
	setAheadOfCalls int
}

// awaitFixture is a DependencyAwait producer's deps over a temp directory, with settable seam answers.
// Its seams record their calls.
type awaitFixture struct {
	deps        DependencyAwaitDeps
	pending     []string
	committed   *PlanAheadRecord
	mergeTip    string
	mergeReason string
	mergeErr    error
	commits     []awaitCommit
	setAheadOf  [][]string
	mergeCalls  int
	alignedTips []string
}

// newAwaitFixture returns a fixture with nothing pending, no committed record and a merge that lands at the tip "abc".
func newAwaitFixture(t *testing.T) *awaitFixture {
	t.Helper()
	root := t.TempDir()
	fixture := &awaitFixture{mergeTip: "abc"}
	fixture.deps = DependencyAwaitDeps{
		RecordPath:     filepath.Join(root, "loom", "plan-ahead.json"),
		RecordLockPath: filepath.Join(root, "locks", "plan-ahead.json.lock"),
		Pending:        func() ([]string, error) { return fixture.pending, nil },
		CommittedRecord: func() (PlanAheadRecord, bool, error) {
			if fixture.committed == nil {
				return PlanAheadRecord{}, false, nil
			}
			return *fixture.committed, true, nil
		},
		CommitRecord: func(message string) error {
			record, _, err := ReadPlanAhead(fixture.deps.RecordPath, fixture.deps.RecordLockPath)
			if err != nil {
				return err
			}
			fixture.commits = append(fixture.commits, awaitCommit{
				message: message, parked: record.Parked, mergedTip: record.MergedTip, merged: record.Merged, settled: record.Settled,
				mergeCalls: fixture.mergeCalls, setAheadOfCalls: len(fixture.setAheadOf),
			})
			fixture.committed = &record
			return nil
		},
		SetAheadOf: func(slugs []string) error {
			fixture.setAheadOf = append(fixture.setAheadOf, slugs)
			return nil
		},
		MergeParent: func(context.Context) (string, string, error) {
			fixture.mergeCalls++
			return fixture.mergeTip, fixture.mergeReason, fixture.mergeErr
		},
		AlignTip: func(tip string) error {
			fixture.alignedTips = append(fixture.alignedTips, tip)
			return nil
		},
	}
	return fixture
}

// seed writes record as the working plan-ahead record.
func (f *awaitFixture) seed(t *testing.T, record PlanAheadRecord) {
	t.Helper()
	err := UpdatePlanAhead(f.deps.RecordPath, f.deps.RecordLockPath, func(PlanAheadRecord, bool) (PlanAheadRecord, error) {
		return record, nil
	})
	if err != nil {
		t.Fatalf("seed the record: %v", err)
	}
}

// call runs one pass of the row named name in phase.
func (f *awaitFixture) call(t *testing.T, name, phase string) (shedengine.Outcome, shedengine.OutputPointer) {
	t.Helper()
	outcome, pointer, err := NewDependencyAwait(name, phase, f.deps).Call(context.Background())
	if err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	return outcome, pointer
}

// record reads the working plan-ahead record, failing the test on a read error.
func (f *awaitFixture) record(t *testing.T) PlanAheadRecord {
	t.Helper()
	record, _, err := ReadPlanAhead(f.deps.RecordPath, f.deps.RecordLockPath)
	if err != nil {
		t.Fatalf("ReadPlanAhead() error = %v", err)
	}
	return record
}

// TestDependencyAwait_Call_IsDoneAtOnce covers the passes that end Done with no merge and no commit.
func TestDependencyAwait_Call_IsDoneAtOnce(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, tt := range []struct {
		name           string
		phase          string
		record         *PlanAheadRecord
		wantSetAheadOf [][]string
	}{
		{name: "no record before the plan", phase: DependencyAwaitBeforePlan},
		{name: "no record after the plan clears the mark once", phase: DependencyAwaitAfterPlan, wantSetAheadOf: [][]string{nil}},
		{name: "verdict ahead before the plan", phase: DependencyAwaitBeforePlan, record: &PlanAheadRecord{Verdict: AheadVerdictAhead}},
		{name: "a settled record before the plan leaves the mark", phase: DependencyAwaitBeforePlan, record: &PlanAheadRecord{Verdict: AheadVerdictWait, Settled: true}},
		{name: "a settled record after the plan clears the mark once", phase: DependencyAwaitAfterPlan, record: &PlanAheadRecord{Verdict: AheadVerdictWait, Settled: true}, wantSetAheadOf: [][]string{nil}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newAwaitFixture(t)
			f.pending = []string{"dep"}
			if tt.record != nil {
				f.seed(t, *tt.record)
			}

			outcome, pointer := f.call(t, NameAheadAwait, tt.phase)

			if outcome != shedengine.Done || !reflect.DeepEqual(pointer, shedengine.OutputPointer{}) {
				t.Errorf("Call() = %v, %+v; want Done and no pointer", outcome, pointer)
			}
			if !reflect.DeepEqual(f.setAheadOf, tt.wantSetAheadOf) || f.mergeCalls != 0 || len(f.commits) != 0 {
				t.Errorf("SetAheadOf calls %v, merge calls %d, commits %+v; want SetAheadOf %v, no merge and no commit",
					f.setAheadOf, f.mergeCalls, f.commits, tt.wantSetAheadOf)
			}
		})
	}
}

// TestDependencyAwait_Call_ParksOnAPendingDependency covers the park mark's write and its single commit.
// It also covers the mark's re-commit for another row.
func TestDependencyAwait_Call_ParksOnAPendingDependency(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	parkCommit := awaitCommit{message: "loom: " + NameAheadAwait + " parked on dep", parked: NameAheadAwait}

	t.Run("a pending dependency yields after committing the mark with the record already holding it", func(t *testing.T) {
		t.Parallel()
		f := newAwaitFixture(t)
		f.pending = []string{"dep"}
		f.seed(t, PlanAheadRecord{Verdict: AheadVerdictWait})

		outcome, pointer := f.call(t, NameAheadAwait, DependencyAwaitBeforePlan)

		if outcome != shedengine.Yield || !reflect.DeepEqual(pointer, shedengine.OutputPointer{}) {
			t.Errorf("Call() = %v, %+v; want Yield and no pointer", outcome, pointer)
		}
		if got := f.record(t).Parked; got != NameAheadAwait {
			t.Errorf("record Parked = %q; want %q", got, NameAheadAwait)
		}
		if !reflect.DeepEqual(f.commits, []awaitCommit{parkCommit}) || f.mergeCalls != 0 {
			t.Errorf("commits %+v, merge calls %d; want the one park commit and no merge", f.commits, f.mergeCalls)
		}
	})

	t.Run("a second call on the same pending dependencies yields with no further commit", func(t *testing.T) {
		t.Parallel()
		f := newAwaitFixture(t)
		f.pending = []string{"dep"}
		f.seed(t, PlanAheadRecord{Verdict: AheadVerdictWait})
		f.call(t, NameAheadAwait, DependencyAwaitBeforePlan)

		outcome, _ := f.call(t, NameAheadAwait, DependencyAwaitBeforePlan)

		if outcome != shedengine.Yield || !reflect.DeepEqual(f.commits, []awaitCommit{parkCommit}) {
			t.Errorf("second Call() = %v, commits %+v; want Yield and still the one park commit", outcome, f.commits)
		}
	})

	t.Run("a committed mark of another row is written and committed again for this row", func(t *testing.T) {
		t.Parallel()
		f := newAwaitFixture(t)
		f.pending = []string{"dep"}
		f.seed(t, PlanAheadRecord{Verdict: AheadVerdictWait, Parked: NameDependencyAwait})
		f.committed = &PlanAheadRecord{Verdict: AheadVerdictWait, Parked: NameDependencyAwait}

		outcome, _ := f.call(t, NameAheadAwait, DependencyAwaitBeforePlan)

		if outcome != shedengine.Yield || !reflect.DeepEqual(f.commits, []awaitCommit{parkCommit}) || f.record(t).Parked != NameAheadAwait {
			t.Errorf("Call() = %v, commits %+v, Parked %q; want Yield and one park commit naming %q",
				outcome, f.commits, f.record(t).Parked, NameAheadAwait)
		}
	})
}

// TestDependencyAwait_Call_MergesOnceNothingIsPending covers the commits of the merge path, in order.
// It checks each seam's call count at each commit.
func TestDependencyAwait_Call_MergesOnceNothingIsPending(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	clearCommit := awaitCommit{message: "loom: " + NameAheadAwait + " cleared the park mark"}
	mergeCommit := awaitCommit{message: "loom: " + NameAheadAwait + " merged the parent at abc", mergedTip: "abc", mergeCalls: 1}
	settleCommit := awaitCommit{
		message: "loom: " + NameAheadAwait + " settled the plan-ahead record", mergedTip: "abc",
		merged: true, settled: true, mergeCalls: 1, setAheadOfCalls: 1,
	}
	for _, tt := range []struct {
		name        string
		phase       string
		record      PlanAheadRecord
		committed   *PlanAheadRecord
		wantCommits []awaitCommit
	}{
		{
			name: "a parked wait before the plan clears the mark alone before it merges", phase: DependencyAwaitBeforePlan,
			record:      PlanAheadRecord{Verdict: AheadVerdictWait, Parked: NameAheadAwait},
			committed:   &PlanAheadRecord{Verdict: AheadVerdictWait, Parked: NameAheadAwait},
			wantCommits: []awaitCommit{clearCommit, mergeCommit, settleCommit},
		},
		{
			name: "verdict ahead after the plan with no mark anywhere commits no clear", phase: DependencyAwaitAfterPlan,
			record:      PlanAheadRecord{Verdict: AheadVerdictAhead},
			committed:   &PlanAheadRecord{Verdict: AheadVerdictAhead},
			wantCommits: []awaitCommit{mergeCommit, settleCommit},
		},
		{
			name: "verdict ahead after the plan with no committed record commits no clear", phase: DependencyAwaitAfterPlan,
			record:      PlanAheadRecord{Verdict: AheadVerdictAhead},
			wantCommits: []awaitCommit{mergeCommit, settleCommit},
		},
		{
			name: "a mark only the committed record holds is cleared and committed", phase: DependencyAwaitAfterPlan,
			record:      PlanAheadRecord{Verdict: AheadVerdictAhead},
			committed:   &PlanAheadRecord{Verdict: AheadVerdictAhead, Parked: NameAheadAwait},
			wantCommits: []awaitCommit{clearCommit, mergeCommit, settleCommit},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newAwaitFixture(t)
			f.seed(t, tt.record)
			f.committed = tt.committed

			outcome, pointer := f.call(t, NameAheadAwait, tt.phase)

			if outcome != shedengine.Done || pointer.Path != f.deps.RecordPath {
				t.Errorf("Call() = %v, %q; want Done at the record", outcome, pointer.Path)
			}
			if !reflect.DeepEqual(f.commits, tt.wantCommits) {
				t.Errorf("commits = %+v; want %+v", f.commits, tt.wantCommits)
			}
			if f.mergeCalls != 1 || !reflect.DeepEqual(f.alignedTips, []string{"abc"}) || !reflect.DeepEqual(f.setAheadOf, [][]string{nil}) {
				t.Errorf("merge calls %d, aligned tips %v, SetAheadOf calls %v; want one merge, the tip abc and one clear",
					f.mergeCalls, f.alignedTips, f.setAheadOf)
			}
		})
	}
}

// TestDependencyAwait_Call_ResumesAfterTheMerge covers a re-entry over a record that already holds the merged tip.
func TestDependencyAwait_Call_ResumesAfterTheMerge(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	f := newAwaitFixture(t)
	f.pending = []string{"dep"}
	f.seed(t, PlanAheadRecord{Verdict: AheadVerdictWait, MergedTip: "abc"})

	outcome, _ := f.call(t, NameAheadAwait, DependencyAwaitBeforePlan)

	wantCommits := []awaitCommit{{
		message: "loom: " + NameAheadAwait + " settled the plan-ahead record", mergedTip: "abc",
		merged: true, settled: true, setAheadOfCalls: 1,
	}}
	if outcome != shedengine.Done || f.mergeCalls != 0 || !reflect.DeepEqual(f.alignedTips, []string{"abc"}) {
		t.Errorf("Call() = %v, merge calls %d, aligned tips %v; want Done, no merge and the tip abc", outcome, f.mergeCalls, f.alignedTips)
	}
	if !reflect.DeepEqual(f.commits, wantCommits) || !f.record(t).Settled {
		t.Errorf("commits = %+v; want only the settle commit, with the record settled", f.commits)
	}
}

// TestDependencyAwait_Call_MergeThatDoesNotRun covers a merge that gives a reason and one that fails.
func TestDependencyAwait_Call_MergeThatDoesNotRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a reason is Stuck with that reason and leaves the record unsettled", func(t *testing.T) {
		t.Parallel()
		f := newAwaitFixture(t)
		f.mergeReason = "the reason; way forward: x"
		f.seed(t, PlanAheadRecord{Verdict: AheadVerdictWait})

		outcome, pointer := f.call(t, NameAheadAwait, DependencyAwaitBeforePlan)

		if outcome != shedengine.Stuck || pointer.Reason != "the reason; way forward: x" {
			t.Errorf("Call() = %v, %q; want Stuck with the merge's reason", outcome, pointer.Reason)
		}
		if record := f.record(t); record.MergedTip != "" || record.Settled {
			t.Errorf("record = %+v; want no merged tip and not settled", record)
		}
		if len(f.alignedTips) != 0 || len(f.setAheadOf) != 0 || len(f.commits) != 0 {
			t.Errorf("aligned tips %v, SetAheadOf calls %v, commits %+v; want none", f.alignedTips, f.setAheadOf, f.commits)
		}
	})

	t.Run("an error is the call's error", func(t *testing.T) {
		t.Parallel()
		f := newAwaitFixture(t)
		f.mergeErr = errors.New("git is gone")
		f.seed(t, PlanAheadRecord{Verdict: AheadVerdictWait})

		_, _, err := NewDependencyAwait(NameAheadAwait, DependencyAwaitBeforePlan, f.deps).Call(context.Background())

		if !errors.Is(err, f.mergeErr) {
			t.Errorf("Call() error = %v; want it to wrap the merge's error", err)
		}
	})
}

// TestParsePlanAhead covers the record's known keys, an unknown key and invalid JSON.
func TestParsePlanAhead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, tt := range []struct {
		name    string
		data    string
		want    PlanAheadRecord
		wantErr bool
	}{
		{
			name: "known keys are decoded and an unknown key is accepted",
			data: `{"verdict":"wait","parked":"Ahead-Await","merged_tip":"abc","settled":true,"later_mark":{"by":"a newer binary"}}`,
			want: PlanAheadRecord{Verdict: AheadVerdictWait, Parked: "Ahead-Await", MergedTip: "abc", Settled: true},
		},
		{name: "invalid JSON is an error", data: `{"verdict":`, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParsePlanAhead([]byte(tt.data))
			if (err != nil) != tt.wantErr || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParsePlanAhead() = %+v, %v; want %+v, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}
