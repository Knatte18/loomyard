// dependencyawait_test.go covers the DependencyAwait producer over a temp directory and fake seams.
// It also covers the plan-ahead record's parser.

package loomshed

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// awaitCommit is what the CommitRecord fake saw at one call, and what the RecordRealign fake committed.
// The record fields are the working record's at that moment; the counts are the other seams' calls made so far.
type awaitCommit struct {
	message         string
	parked          string
	mergedTip       string
	realigned       bool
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

	// recaptureReason is what Recapture answers, and recaptures holds the tips it was called with.
	recaptureReason string
	recaptures      []string
	// findings are the plan gate's findings, and gateRuns counts its runs.
	findings []PlanGateFinding
	gateRuns int
	// proposal is what Realign answers, and realigns holds each request.
	proposal RealignProposal
	realigns []RealignRequest
	// cap is the re-align cap.
	cap int
	// recordRefusal is what RecordRealign answers; recorded holds each recording's entries.
	recordRefusal string
	recorded      [][]RealignEntry
	// recordErr is what RecordRealign fails with.
	recordErr error
	// stucks is the number of Stucks the run's history holds; call records each one it returns.
	stucks int
}

// newAwaitFixture returns a fixture with nothing pending, no committed record and a merge that lands at the tip "abc".
// Its re-capture passes, its plan gate finds nothing, its fixer proposes no entry and its cap is 2 cards.
// A recording that lands writes its titles into the plan amendment record and commits as the decision verb does.
func newAwaitFixture(t *testing.T) *awaitFixture {
	t.Helper()
	root := t.TempDir()
	fixture := &awaitFixture{mergeTip: "abc", cap: 2, proposal: RealignProposal{ReportPath: "/scratch/report.yaml"}}
	snapshot := func(message string) {
		record, _, err := ReadPlanAhead(fixture.deps.RecordPath, fixture.deps.RecordLockPath)
		if err != nil {
			t.Error(err)
			return
		}
		fixture.commits = append(fixture.commits, awaitCommit{
			message: message, parked: record.Parked, mergedTip: record.MergedTip, realigned: record.Realigned, merged: record.Merged, settled: record.Settled,
			mergeCalls: fixture.mergeCalls, setAheadOfCalls: len(fixture.setAheadOf),
		})
		fixture.committed = &record
	}
	fixture.deps = DependencyAwaitDeps{
		RecordPath:     filepath.Join(root, "loom", "plan-ahead.json"),
		RecordLockPath: filepath.Join(root, "locks", "plan-ahead.json.lock"),
		AmendmentPath:  filepath.Join(root, "loom", "amendment.yaml"),
		SnapshotsDir:   filepath.Join(root, "loom", "ahead"),
		Pending:        func() ([]string, error) { return fixture.pending, nil },
		CommittedRecord: func() (PlanAheadRecord, bool, error) {
			if fixture.committed == nil {
				return PlanAheadRecord{}, false, nil
			}
			return *fixture.committed, true, nil
		},
		CommitRecord: func(message string) error {
			snapshot(message)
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
		LandingCommits: func(string, string, []string) (map[string][]string, error) { return nil, nil },
		Recapture: func(_ context.Context, tip string) (string, error) {
			fixture.recaptures = append(fixture.recaptures, tip)
			return fixture.recaptureReason, nil
		},
		PlanGate: func() ([]PlanGateFinding, error) {
			fixture.gateRuns++
			return fixture.findings, nil
		},
		Realign: func(_ context.Context, request RealignRequest) (RealignProposal, error) {
			fixture.realigns = append(fixture.realigns, request)
			return fixture.proposal, nil
		},
		RealignCap: func() (int, string, error) { return fixture.cap, "arras.plan_ahead.realign_cap", nil },
		StuckCount: func(string) (int, error) { return fixture.stucks, nil },
		RecordRealign: func(entries []RealignEntry) (string, error) {
			if fixture.recordErr != nil {
				return "", fixture.recordErr
			}
			if fixture.recordRefusal != "" {
				return fixture.recordRefusal, nil
			}
			fixture.recorded = append(fixture.recorded, entries)
			for _, entry := range entries {
				if err := AppendAmendment(fixture.deps.AmendmentPath, entry.Title, time.Unix(0, 0)); err != nil {
					return "", err
				}
			}
			snapshot("loom: decision add")
			return "", nil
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

// amend writes a plan amendment record holding title, as a hand-recorded amending entry does.
func (f *awaitFixture) amend(t *testing.T, title string) {
	t.Helper()
	if err := AppendAmendment(f.deps.AmendmentPath, title, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
}

// call runs one pass of the row named name in phase, and records a Stuck it returns in the history.
func (f *awaitFixture) call(t *testing.T, name, phase string) (shedengine.Outcome, shedengine.OutputPointer) {
	t.Helper()
	outcome, pointer, err := NewDependencyAwait(name, phase, f.deps).Call(context.Background())
	if err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	if outcome == shedengine.Stuck {
		f.stucks++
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

// messages returns the message of each commit made so far.
func (f *awaitFixture) messages() []string {
	messages := make([]string, len(f.commits))
	for i, commit := range f.commits {
		messages[i] = commit.message
	}
	return messages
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
		{name: "a settled record after the plan with no amendment clears the mark once", phase: DependencyAwaitAfterPlan, record: &PlanAheadRecord{Verdict: AheadVerdictWait, Settled: true}, wantSetAheadOf: [][]string{nil}},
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
			if !reflect.DeepEqual(f.setAheadOf, tt.wantSetAheadOf) || f.mergeCalls != 0 || len(f.commits) != 0 || f.gateRuns != 0 {
				t.Errorf("SetAheadOf calls %v, merge calls %d, commits %+v, gate runs %d; want SetAheadOf %v, no merge, commit or gate",
					f.setAheadOf, f.mergeCalls, f.commits, f.gateRuns, tt.wantSetAheadOf)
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

// TestDependencyAwait_Call_MergesOnceNothingIsPending covers the commits of Ahead-Await's merge path, in order.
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
		record      PlanAheadRecord
		committed   *PlanAheadRecord
		wantCommits []awaitCommit
	}{
		{
			name:        "a parked wait clears the mark alone before it merges",
			record:      PlanAheadRecord{Verdict: AheadVerdictWait, Parked: NameAheadAwait},
			committed:   &PlanAheadRecord{Verdict: AheadVerdictWait, Parked: NameAheadAwait},
			wantCommits: []awaitCommit{clearCommit, mergeCommit, settleCommit},
		},
		{
			name:        "a wait with no mark anywhere commits no clear",
			record:      PlanAheadRecord{Verdict: AheadVerdictWait},
			wantCommits: []awaitCommit{mergeCommit, settleCommit},
		},
		{
			name:        "a mark only the committed record holds is cleared and committed",
			record:      PlanAheadRecord{Verdict: AheadVerdictWait},
			committed:   &PlanAheadRecord{Verdict: AheadVerdictWait, Parked: NameAheadAwait},
			wantCommits: []awaitCommit{clearCommit, mergeCommit, settleCommit},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newAwaitFixture(t)
			f.seed(t, tt.record)
			f.committed = tt.committed

			outcome, pointer := f.call(t, NameAheadAwait, DependencyAwaitBeforePlan)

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
			if len(f.recaptures)+f.gateRuns+len(f.realigns) != 0 {
				t.Errorf("recaptures %v, gate runs %d, fixer runs %d; want none before the plan", f.recaptures, f.gateRuns, len(f.realigns))
			}
		})
	}
}

// TestDependencyAwait_Call_MergeErrorIsTheCallsError covers a merge that fails rather than giving a reason.
func TestDependencyAwait_Call_MergeErrorIsTheCallsError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	f := newAwaitFixture(t)
	f.mergeErr = errors.New("git is gone")
	f.seed(t, PlanAheadRecord{Verdict: AheadVerdictWait})

	_, _, err := NewDependencyAwait(NameAheadAwait, DependencyAwaitBeforePlan, f.deps).Call(context.Background())

	if !errors.Is(err, f.mergeErr) {
		t.Errorf("Call() error = %v; want it to wrap the merge's error", err)
	}
}

// TestDependencyAwait_Call_ReAligns covers Dependency-Await's steps after the merge:
// the re-capture, the gate, the fixer, the recording, the merged mark and the route, and each re-entry's skips.
func TestDependencyAwait_Call_ReAligns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const dependency = "dep-a"
	ahead := PlanAheadRecord{Verdict: AheadVerdictAhead, Dependencies: []PlanAheadDependency{{Slug: dependency}}}
	mergeCommit := "loom: " + NameDependencyAwait + " merged the parent at abc"
	mergedMark := "loom: " + NameDependencyAwait + " marked the plan-ahead record merged"
	settled := "loom: " + NameDependencyAwait + " settled the plan-ahead record"
	entry := RealignEntry{Title: "Follow the landed client", Decision: "Card 2 calls the landed client.", Rationale: "It was renamed.", Cards: []string{"api-client"}, Findings: []string{"F1"}}

	t.Run("a clean gate with no proposed entry settles, clears the mark and is Done", func(t *testing.T) {
		t.Parallel()
		f := newAwaitFixture(t)
		f.seed(t, ahead)

		outcome, pointer := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)

		if outcome != shedengine.Done {
			t.Fatalf("Call() = %v (%s); want Done", outcome, pointer.Reason)
		}
		want := []string{mergeCommit, "loom: " + NameDependencyAwait + " found no re-align entry to record", mergedMark, settled}
		if !reflect.DeepEqual(f.messages(), want) {
			t.Errorf("commits = %q; want %q", f.messages(), want)
		}
		if !reflect.DeepEqual(f.recaptures, []string{"abc"}) || !reflect.DeepEqual(f.alignedTips, []string{"abc"}) || !reflect.DeepEqual(f.setAheadOf, [][]string{nil}) {
			t.Errorf("recaptures %v, aligned tips %v, SetAheadOf %v; want one each on abc and one clear", f.recaptures, f.alignedTips, f.setAheadOf)
		}
		wantRequest := []RealignRequest{{Dependencies: []string{dependency}, MergedTip: "abc"}}
		if !reflect.DeepEqual(f.realigns, wantRequest) {
			t.Errorf("fixer requests = %+v; want %+v", f.realigns, wantRequest)
		}
	})

	t.Run("entries under the cap are recorded with the realigned mark and reroute with the board mark kept", func(t *testing.T) {
		t.Parallel()
		f := newAwaitFixture(t)
		f.seed(t, ahead)
		f.findings = []PlanGateFinding{{ID: "F1", Card: "2", Text: "glyph-not-found/2[blocking]: Client"}}
		f.proposal.Entries = []RealignEntry{entry, {Title: "Carry the new flag", Decision: "Some card sets the flag.", Rationale: "It landed."}}

		outcome, pointer := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)

		if outcome != shedengine.Stuck || !pointer.Reroute {
			t.Fatalf("Call() = %v, %+v; want a Stuck taking the reroute edge", outcome, pointer)
		}
		wantRecorded := []RealignEntry{
			{Title: entry.Title, Decision: entry.Decision + " Cards: api-client.", Rationale: entry.Rationale, Cards: entry.Cards, Findings: entry.Findings},
			{Title: "Carry the new flag", Decision: "Some card sets the flag. Cards: none named; some card of the plan must carry this entry.", Rationale: "It landed."},
		}
		if !reflect.DeepEqual(f.recorded, [][]RealignEntry{wantRecorded}) {
			t.Errorf("recorded = %+v; want %+v", f.recorded, wantRecorded)
		}
		if recording := f.commits[1]; recording.message != "loom: decision add" || !recording.realigned {
			t.Errorf("recording commit = %+v; want the realigned mark in the entries' commit", recording)
		}
		record := f.record(t)
		if !reflect.DeepEqual(record.RealignedTitles, []string{entry.Title, "Carry the new flag"}) || !record.Merged || !record.Settled {
			t.Errorf("record = %+v; want the recorded titles, merged and settled", record)
		}
		if len(f.setAheadOf) != 0 {
			t.Errorf("SetAheadOf calls = %v; want the board mark kept until the Done on re-entry", f.setAheadOf)
		}
	})

	t.Run("a re-entry over the settled record with the amendment present routes again", func(t *testing.T) {
		t.Parallel()
		f := newAwaitFixture(t)
		f.seed(t, PlanAheadRecord{Verdict: AheadVerdictAhead, MergedTip: "abc", Realigned: true, Merged: true, Settled: true})
		f.amend(t, entry.Title)

		outcome, pointer := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)

		if outcome != shedengine.Stuck || !pointer.Reroute || f.gateRuns+len(f.realigns)+len(f.commits) != 0 {
			t.Errorf("Call() = %v, %+v with %d gate runs, %d fixer runs, commits %v; want a reroute with nothing run or committed",
				outcome, pointer, f.gateRuns, len(f.realigns), f.messages())
		}
	})

	t.Run("a re-entry after the entries were recorded records none and goes on to the merged mark", func(t *testing.T) {
		t.Parallel()
		f := newAwaitFixture(t)
		seeded := PlanAheadRecord{Verdict: AheadVerdictAhead, MergedTip: "abc", Realigned: true, RealignedTitles: []string{entry.Title}}
		f.seed(t, seeded)
		f.committed = &seeded
		f.amend(t, entry.Title)

		outcome, pointer := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)

		if outcome != shedengine.Stuck || !pointer.Reroute {
			t.Errorf("Call() = %v, %+v; want a reroute", outcome, pointer)
		}
		if len(f.realigns)+len(f.recorded) != 0 || !reflect.DeepEqual(f.messages(), []string{mergedMark, settled}) {
			t.Errorf("fixer runs %d, recordings %d, commits %q; want no fixer, no recording, then the merged and settled marks",
				len(f.realigns), len(f.recorded), f.messages())
		}
	})

	marked := PlanAheadRecord{Verdict: AheadVerdictAhead, MergedTip: "abc", Realigned: true, RealignedTitles: []string{entry.Title}}
	for _, tt := range []struct {
		name      string
		committed PlanAheadRecord
	}{
		{name: "a realigned mark the committed record lacks is cleared and the fixer runs again", committed: PlanAheadRecord{Verdict: AheadVerdictAhead, MergedTip: "abc"}},
		{name: "a committed realigned mark whose titles no amendment holds is cleared and the fixer runs again", committed: marked},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newAwaitFixture(t)
			f.seed(t, marked)
			f.committed = &tt.committed
			f.proposal.Entries = []RealignEntry{entry}

			outcome, pointer := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)

			if outcome != shedengine.Stuck || !pointer.Reroute {
				t.Errorf("Call() = %v, %+v; want a reroute", outcome, pointer)
			}
			if len(f.realigns) != 1 || len(f.recorded) != 1 {
				t.Errorf("fixer runs %d, recordings %d; want one of each", len(f.realigns), len(f.recorded))
			}
		})
	}

	t.Run("a resume over a merged record runs the gate and the route alone", func(t *testing.T) {
		t.Parallel()
		f := newAwaitFixture(t)
		f.seed(t, PlanAheadRecord{Verdict: AheadVerdictAhead, MergedTip: "abc", Realigned: true, Merged: true})

		outcome, _ := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)

		if outcome != shedengine.Done || f.gateRuns != 1 || len(f.recaptures)+len(f.realigns)+len(f.alignedTips) != 0 {
			t.Errorf("Call() = %v with %d gate runs, recaptures %v, fixer runs %d, aligned tips %v; want Done after the gate alone",
				outcome, f.gateRuns, f.recaptures, len(f.realigns), f.alignedTips)
		}
	})
}

// TestDependencyAwait_Call_Stucks reaches each Stuck of the rows on the engine and checks its way forward.
// The merge refusals pass through the merge's own reason at both rows.
func TestDependencyAwait_Call_Stucks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	ahead := PlanAheadRecord{Verdict: AheadVerdictAhead, Dependencies: []PlanAheadDependency{{Slug: "dep-a"}}}
	wait := PlanAheadRecord{Verdict: AheadVerdictWait}
	threeCards := []RealignEntry{
		{Title: "A", Decision: "D", Rationale: "R", Cards: []string{"one", "two"}},
		{Title: "B", Decision: "D", Rationale: "R"},
	}
	const mergeRefusal = "the task branch task holds abc1234 own work, which parent branch main lacks; way forward: move them off it, then run \"lym loom resume\""

	type stuckRow struct {
		name   string
		row    string
		phase  string
		record PlanAheadRecord
		setup  func(f *awaitFixture)
		// failsFirst has a first call end in an error before the call whose Stuck is checked.
		failsFirst bool
		// lostFirst has a first call's Stuck lost before the history records it.
		lostFirst bool
		want      []string
		check     func(t *testing.T, f *awaitFixture)
		// wantSpendsPause expects a halt that spends the pause_after naming the row.
		wantSpendsPause bool
	}
	// overCapShown checks a pass that returned the over-cap Stuck after an earlier pass failed or lost it.
	overCapShown := func(t *testing.T, f *awaitFixture) {
		if record := f.record(t); record.RealignOverCap == "" || record.RealignOverCapStuck != 1 || !record.Merged || record.Settled || len(f.realigns) != 1 {
			t.Errorf("record = %+v with %d fixer runs; want the reason kept for the first Stuck, merged, unsettled and one fixer run", record, len(f.realigns))
		}
	}
	tests := []stuckRow{
		{
			name: "a pause that ends the parent lock wait", row: NameDependencyAwait, phase: DependencyAwaitAfterPlan, record: ahead,
			setup: func(f *awaitFixture) {
				f.mergeReason, f.mergeErr = "halted while waiting for the parent lock; way forward: resume", parentlock.ErrPaused
			},
			want:            []string{"waiting for the parent lock"},
			check:           func(*testing.T, *awaitFixture) {},
			wantSpendsPause: true,
		},
		{
			name: "the re-align cap after the aligned tip failed once", row: NameDependencyAwait, phase: DependencyAwaitAfterPlan, record: ahead,
			setup: func(f *awaitFixture) {
				f.proposal.Entries = threeCards
				align, failed := f.deps.AlignTip, false
				f.deps.AlignTip = func(tip string) error {
					if !failed {
						failed = true
						return errors.New("disk full")
					}
					return align(tip)
				}
			},
			failsFirst: true,
			want:       []string{"/scratch/report.yaml", "changing 3 plan cards", "no entry is recorded"},
			check:      overCapShown,
		},
		{
			name: "the re-align cap after the commit before its Stuck failed once", row: NameDependencyAwait, phase: DependencyAwaitAfterPlan, record: ahead,
			setup: func(f *awaitFixture) {
				f.proposal.Entries = threeCards
				commit, failed := f.deps.CommitRecord, false
				f.deps.CommitRecord = func(message string) error {
					if !failed && strings.Contains(message, "reported the re-align entries") {
						failed = true
						return errors.New("records locked")
					}
					return commit(message)
				}
			},
			failsFirst: true,
			want:       []string{"/scratch/report.yaml", "changing 3 plan cards", "no entry is recorded"},
			check:      overCapShown,
		},
		{
			name: "the re-align cap after a crash lost its first Stuck", row: NameDependencyAwait, phase: DependencyAwaitAfterPlan, record: ahead,
			setup:     func(f *awaitFixture) { f.proposal.Entries = threeCards },
			lostFirst: true,
			want:      []string{"/scratch/report.yaml", "changing 3 plan cards", "no entry is recorded"},
			check:     overCapShown,
		},
		{
			name: "a fixer that could not run", row: NameDependencyAwait, phase: DependencyAwaitAfterPlan, record: ahead,
			setup: func(f *awaitFixture) {
				f.proposal.Halt = "the attempt record does not decode; way forward: remove /records/attempts.json"
			},
			want: []string{"way forward: remove /records/attempts.json"},
			check: func(t *testing.T, f *awaitFixture) {
				if record := f.record(t); record.Realigned || record.Merged {
					t.Errorf("record = %+v; want neither realigned nor merged", record)
				}
				_, pointer := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)
				if pointer.Reason != f.proposal.Halt {
					t.Errorf("reason = %q; want the halt unchanged", pointer.Reason)
				}
			},
		},
		{
			name: "the re-align cap", row: NameDependencyAwait, phase: DependencyAwaitAfterPlan, record: ahead,
			setup: func(f *awaitFixture) { f.proposal.Entries = threeCards },
			want: []string{"/scratch/report.yaml", "changing 3 plan cards, over arras.plan_ahead.realign_cap of 2", "no entry is recorded",
				`"lym loom decision add --amends-plan"`, `"lym loom resume"`, "Plan-Burler-Review", `"lym loom goto --to Plan-Write"`, "drops the report's proposals"},
			check: func(t *testing.T, f *awaitFixture) {
				record := f.record(t)
				if !record.Realigned || len(record.RealignedTitles) != 0 || !record.Merged || record.Settled || len(f.recorded) != 0 {
					t.Errorf("record = %+v with %d recordings; want realigned with no entry, merged, unsettled and nothing recorded", record, len(f.recorded))
				}
				if !reflect.DeepEqual(f.alignedTips, []string{"abc"}) {
					t.Errorf("aligned tips = %v; want abc", f.alignedTips)
				}
				f.amend(t, "A hand-recorded call")
				outcome, pointer := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)
				if outcome != shedengine.Stuck || !pointer.Reroute || len(f.realigns) != 1 {
					t.Errorf("resume after a hand-recorded entry = %v, %+v with %d fixer runs; want a reroute and no second fixer", outcome, pointer, len(f.realigns))
				}
			},
		},
		{
			name: "gate findings with no amending entry", row: NameDependencyAwait, phase: DependencyAwaitAfterPlan, record: ahead,
			setup: func(f *awaitFixture) {
				f.findings = []PlanGateFinding{{ID: "F1", Text: "path-missing/2[blocking]: x.go"}}
			},
			want: []string{"F1 path-missing/2[blocking]: x.go", `"lym loom decision add --amends-plan"`, `"lym loom resume"`, "Plan-Burler-Review", `"lym loom goto --to Plan-Write"`},
			check: func(t *testing.T, f *awaitFixture) {
				if record := f.record(t); !record.Merged || record.Settled || len(f.setAheadOf) != 0 {
					t.Errorf("record = %+v, SetAheadOf %v; want merged, unsettled and the board mark kept", record, f.setAheadOf)
				}
			},
		},
		{
			name: "a refused re-capture", row: NameDependencyAwait, phase: DependencyAwaitAfterPlan, record: ahead,
			setup: func(f *awaitFixture) {
				f.recaptureReason = "drift capture halt: drift defer: the capture ended failed (exit 2); way forward: lym drift capture followed by lym loom resume, or lym drift defer followed by lym loom resume"
			},
			want: []string{"drift capture halt: ", "lym drift capture followed by lym loom resume", "lym drift defer followed by lym loom resume"},
			check: func(t *testing.T, f *awaitFixture) {
				if f.gateRuns+len(f.realigns) != 0 || f.record(t).Merged {
					t.Errorf("gate runs %d, fixer runs %d; want none after a refused re-capture", f.gateRuns, len(f.realigns))
				}
				// The resume after lym drift capture or lym drift defer: the re-capture then passes.
				f.recaptureReason = ""
				outcome, pointer := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)
				if outcome != shedengine.Done || f.gateRuns != 1 {
					t.Errorf("resume = %v (%s) with %d gate runs; want Done after one gate run", outcome, pointer.Reason, f.gateRuns)
				}
			},
		},
		{
			name: "a fixer report that fails Go's check", row: NameDependencyAwait, phase: DependencyAwaitAfterPlan, record: ahead,
			setup: func(f *awaitFixture) {
				f.proposal.Failure = "the ahead-align fixer of Dependency-Await gave no re-align report that passes Go's check (no entry covers the finding F1)"
			},
			want: []string{"no entry covers the finding F1", `"lym loom resume" in the task worktree, which runs the fixer again`, `"lym loom goto --to Plan-Write"`},
			check: func(t *testing.T, f *awaitFixture) {
				if record := f.record(t); record.Realigned || record.Merged {
					t.Errorf("record = %+v; want neither realigned nor merged", record)
				}
			},
		},
		{
			name: "a recording the decision verb refuses", row: NameDependencyAwait, phase: DependencyAwaitAfterPlan, record: ahead,
			setup: func(f *awaitFixture) {
				f.proposal.Entries = threeCards[1:]
				f.recordRefusal = "the decision record differs from its committed copy; way forward: restore it"
			},
			want: []string{"the re-align entries were not recorded", "differs from its committed copy", `once its cause is cleared, "lym loom resume" in the task worktree, which runs the fixer again`, `"lym loom goto --to Plan-Write"`},
			check: func(t *testing.T, f *awaitFixture) {
				if record := f.record(t); record.Realigned || len(record.RealignedTitles) != 0 {
					t.Errorf("record = %+v; want the realigned mark put back", record)
				}
			},
		},
	}
	for _, at := range []struct {
		row, phase string
		record     PlanAheadRecord
	}{{NameAheadAwait, DependencyAwaitBeforePlan, wait}, {NameDependencyAwait, DependencyAwaitAfterPlan, ahead}} {
		tests = append(tests, stuckRow{
			name: "a refusal that blocks the merge at " + at.row, row: at.row, phase: at.phase, record: at.record,
			setup: func(f *awaitFixture) { f.mergeReason = mergeRefusal },
			want:  []string{mergeRefusal},
			check: func(t *testing.T, f *awaitFixture) {
				if record := f.record(t); record.MergedTip != "" || record.Settled || len(f.alignedTips) != 0 {
					t.Errorf("record = %+v, aligned tips %v; want no merged tip, unsettled and no aligned tip", record, f.alignedTips)
				}
			},
		})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newAwaitFixture(t)
			f.seed(t, tt.record)
			tt.setup(f)
			if tt.failsFirst {
				if _, _, err := NewDependencyAwait(tt.row, tt.phase, f.deps).Call(context.Background()); err == nil {
					t.Fatal("first Call() error = nil; want the seam's failure")
				}
			}
			if tt.lostFirst {
				if outcome, _, err := NewDependencyAwait(tt.row, tt.phase, f.deps).Call(context.Background()); err != nil || outcome != shedengine.Stuck {
					t.Fatalf("first Call() = %v, %v; want the Stuck that is then lost", outcome, err)
				}
			}

			outcome, pointer := f.call(t, tt.row, tt.phase)

			if outcome != shedengine.Stuck || pointer.Reroute {
				t.Fatalf("Call() = %v, %+v; want a Stuck halting the run", outcome, pointer)
			}
			if pointer.Halt != tt.wantSpendsPause || pointer.ClearPauseAfter != tt.wantSpendsPause {
				t.Errorf("Halt, ClearPauseAfter = %v, %v; want both %v", pointer.Halt, pointer.ClearPauseAfter, tt.wantSpendsPause)
			}
			if !strings.Contains(pointer.Reason, "way forward") {
				t.Errorf("reason %q names no way forward", pointer.Reason)
			}
			for _, want := range tt.want {
				if !strings.Contains(pointer.Reason, want) {
					t.Errorf("reason %q; want it to name %q", pointer.Reason, want)
				}
			}
			tt.check(t, f)
		})
	}
}

// TestDependencyAwait_Call_RecordingErrorIsTheCallsError covers a recording that fails rather than being refused.
// The realigned mark is put back.
func TestDependencyAwait_Call_RecordingErrorIsTheCallsError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	f := newAwaitFixture(t)
	f.seed(t, PlanAheadRecord{Verdict: AheadVerdictAhead})
	f.proposal.Entries = []RealignEntry{{Title: "T", Decision: "D", Rationale: "R"}}
	f.recordErr = errors.New("the records checkout is gone")

	_, _, err := NewDependencyAwait(NameDependencyAwait, DependencyAwaitAfterPlan, f.deps).Call(context.Background())

	if !errors.Is(err, f.recordErr) {
		t.Errorf("Call() error = %v; want it to wrap the recording's error", err)
	}
	if record := f.record(t); record.Realigned || len(record.RealignedTitles) != 0 {
		t.Errorf("record = %+v; want the realigned mark put back", record)
	}
}

// TestDependencyAwait_Flow drives one run of the row over three passes:
// it parks on a pending dependency, merges the parent once nothing is pending, and settles the record.
func TestDependencyAwait_Flow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	f := newAwaitFixture(t)
	f.pending = []string{"dep"}
	f.seed(t, PlanAheadRecord{Verdict: AheadVerdictAhead})
	prefix := "loom: " + NameDependencyAwait

	want := []string{prefix + " parked on dep"}
	outcome, _ := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)
	if record := f.record(t); outcome != shedengine.Yield || record.Parked != NameDependencyAwait || record.MergedTip != "" {
		t.Errorf("first pass = %q, record %+v; want Yield, parked and unmerged", outcome, record)
	}
	if !reflect.DeepEqual(f.messages(), want) {
		t.Errorf("first pass commits = %q; want %q", f.messages(), want)
	}

	f.pending, f.recaptureReason = nil, "the capture drifted"
	want = append(want, prefix+" cleared the park mark", prefix+" merged the parent at abc")
	outcome, pointer := f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)
	record := f.record(t)
	if outcome != shedengine.Stuck || pointer.Reason != "the capture drifted" || record.Parked != "" || record.MergedTip != "abc" || record.Settled {
		t.Errorf("second pass = %q (%q), record %+v; want the capture's Stuck, unparked, merged at abc and unsettled", outcome, pointer.Reason, record)
	}
	if !reflect.DeepEqual(f.messages(), want) {
		t.Errorf("second pass commits = %q; want %q", f.messages(), want)
	}

	f.recaptureReason = ""
	want = append(want, prefix+" found no re-align entry to record", prefix+" marked the plan-ahead record merged", prefix+" settled the plan-ahead record")
	outcome, _ = f.call(t, NameDependencyAwait, DependencyAwaitAfterPlan)
	if record := f.record(t); outcome != shedengine.Done || !record.Merged || !record.Settled {
		t.Errorf("third pass = %q, record %+v; want Done, merged and settled", outcome, record)
	}
	if !reflect.DeepEqual(f.messages(), want) || f.mergeCalls != 1 || !reflect.DeepEqual(f.setAheadOf, [][]string{nil}) {
		t.Errorf("third pass commits = %q, merge calls %d, SetAheadOf %v; want %q, one merge and one clear", f.messages(), f.mergeCalls, f.setAheadOf, want)
	}
}

// TestDecideAwait covers the step each state of a pass leads to.
func TestDecideAwait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// waiting is a found, unsettled record with a wait verdict, and merged is one whose merge has returned.
	waiting := awaitFacts{found: true, waitVerdict: true}
	merged := awaitFacts{found: true, waitVerdict: true, pendingRead: true, mergeRan: true}
	with := func(base awaitFacts, change func(*awaitFacts)) awaitFacts {
		change(&base)
		return base
	}
	settled := awaitFacts{found: true, settled: true, afterPlan: true}

	for _, tt := range []struct {
		name  string
		facts awaitFacts
		want  awaitStep
	}{
		{"no record before the plan is done", awaitFacts{}, awaitDone},
		{"a before-plan row with a verdict other than wait is done", awaitFacts{found: true}, awaitDone},
		{"a settled record after the plan reads the amendment", settled, awaitReadAmendment},
		{"an amendment reroutes", with(settled, func(f *awaitFacts) { f.amendmentRead, f.amended = true, true }), awaitReroute},
		{"a settled record without an amendment clears the mark", with(settled, func(f *awaitFacts) { f.amendmentRead = true }), awaitClearAheadOf},
		{"an unmerged record reads the pending dependencies", waiting, awaitReadPending},
		{"a pending dependency parks", with(waiting, func(f *awaitFacts) { f.pendingRead, f.pending = true, 2 }), awaitPark},
		{"no pending dependency merges the parent", with(waiting, func(f *awaitFacts) { f.pendingRead = true }), awaitMergeParent},
		{"a paused merge halts", with(merged, func(f *awaitFacts) { f.mergePaused, f.mergeFailed, f.mergeStuck = true, true, "paused" }), awaitHaltOnPause},
		{"a failed merge fails", with(merged, func(f *awaitFacts) { f.mergeFailed = true }), awaitFailOnMerge},
		{"a merge that did not run is stuck", with(merged, func(f *awaitFacts) { f.mergeStuck = "conflict" }), awaitStuckOnMerge},
		{"a merge marks its tip", merged, awaitMarkMergedTip},
		{"a merged tip after the plan re-aligns", awaitFacts{found: true, afterPlan: true, hasMergedTip: true}, awaitRealign},
		{"a merged tip before the plan settles", awaitFacts{found: true, waitVerdict: true, hasMergedTip: true}, awaitSettle},
	} {
		if got := decideAwait(tt.facts); got != tt.want {
			t.Errorf("%s: decideAwait(%+v) = %d; want %d", tt.name, tt.facts, got, tt.want)
		}
	}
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
			data: `{"verdict":"wait","parked":"Ahead-Await","merged_tip":"abc","realigned":true,"realigned_titles":["T"],"realign_over_cap":"C","realign_over_cap_stuck":2,"settled":true,"later_mark":{"by":"a newer binary"}}`,
			want: PlanAheadRecord{Verdict: AheadVerdictWait, Parked: "Ahead-Await", MergedTip: "abc", Realigned: true, RealignedTitles: []string{"T"}, RealignOverCap: "C", RealignOverCapStuck: 2, Settled: true},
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

// TestPlanGateFindings covers the blocking findings' numbers and cards, with an informational finding left out.
// It also covers a plan that does not parse, which is one finding naming no card, and a plan that cannot be read.
func TestPlanGateFindings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// finding is what a row expects of one returned finding: its ID, its card and the check its text opens with.
	type finding struct{ id, card, check string }
	for _, tt := range []struct {
		name string
		// create and use are the targets of a one-card go plan; an empty create writes no plan through them.
		create, use string
		// overview is the raw overview of a plan that is not rendered.
		overview string
		want     []finding
		// unreadable puts a directory where the overview file belongs.
		unreadable bool
		wantErr    bool
	}{
		{
			name: "an informational finding is left out beside a blocking one", create: "newpkg#Bar", use: "sub#Missing",
			want: []finding{{"F1", "1-first-card", "glyph-not-found"}},
		},
		{
			name: "blocking findings are numbered in order", create: "sub#Foo", use: "sub#Missing",
			want: []finding{{"F1", "1-first-card", "glyph-not-found"}, {"F2", "1-first-card", "create-already-exists"}},
		},
		{name: "a plan that does not parse", overview: "not a plan\n", want: []finding{{id: "F1"}}},
		{name: "an overview that cannot be read", unreadable: true, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			worktree := plankit.Repo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})
			if tt.create != "" {
				seedGlyphPlanFixture(t, anchor, true, tt.create, tt.use)
			}
			if tt.overview != "" {
				plankit.WriteTree(t, anchor, map[string]string{"_lym/plan/00-overview.md": tt.overview})
			}
			if tt.unreadable {
				plankit.WriteTree(t, anchor, map[string]string{"_lym/plan/00-overview.md/inside": ""})
			}
			index := planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil)

			findings, err := PlanGateFindings(anchor, worktree, index, PlanContext{SkipAheadSnapshots: true})

			if (err != nil) != tt.wantErr || len(findings) != len(tt.want) {
				t.Fatalf("PlanGateFindings() = %+v, %v; want %d findings, error %v", findings, err, len(tt.want), tt.wantErr)
			}
			for i, want := range tt.want {
				got := findings[i]
				if got.ID != want.id || got.Card != want.card || got.Text == "" || !strings.HasPrefix(got.Text, want.check) {
					t.Errorf("finding %d = %+v; want %s on card %q of check %q", i, got, want.id, want.card, want.check)
				}
			}
		})
	}
}
