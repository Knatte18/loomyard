// aheadcheck_test.go covers the Ahead-Check producer over a temp directory and fake seams.
// It also covers the plan-ahead record's tolerant rewrite and the verdict file's parser.

package loomshed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// aheadStart is the fixture clock's first reading.
var aheadStart = time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)

// aheadSession is a check session stand-in that writes verdict to the verdict file and returns outcome.
type aheadSession struct {
	path    string
	verdict string
	outcome shedengine.Outcome
	calls   int
}

// Call implements shedengine.ShedProducer.
func (s *aheadSession) Call(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	s.calls++
	if s.verdict != "" {
		if err := os.WriteFile(s.path, []byte(s.verdict), 0o644); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
	}
	return s.outcome, shedengine.OutputPointer{}, nil
}

// aheadFixture is an Ahead-Check producer's deps over a temp anchor, with a settable clock and dependency list.
// Its seams record the plan-ahead marks set and the snapshots read.
type aheadFixture struct {
	deps      AheadCheckDeps
	session   *aheadSession
	now       time.Time
	depends   []AheadDependency
	snapshots map[string]AheadSnapshot
	marks     [][]string
	reads     []string
}

// newAheadFixture returns a fixture whose session writes no verdict and returns Done, and whose snapshot wait is an hour.
func newAheadFixture(t *testing.T) *aheadFixture {
	t.Helper()
	root := t.TempDir()
	fixture := &aheadFixture{now: aheadStart, snapshots: map[string]AheadSnapshot{}}
	fixture.deps = AheadCheckDeps{
		RecordPath:     filepath.Join(root, "loom", "plan-ahead.json"),
		RecordLockPath: filepath.Join(root, "locks", "plan-ahead.json.lock"),
		SnapshotsDir:   filepath.Join(root, "loom", "ahead"),
		VerdictPath:    filepath.Join(root, "loom", "ahead-verdict.yaml"),
		Dependencies:   func() ([]AheadDependency, error) { return fixture.depends, nil },
		Snapshot: func(slug string) (AheadSnapshot, error) {
			fixture.reads = append(fixture.reads, slug)
			snapshot, ok := fixture.snapshots[slug]
			if !ok {
				return AheadSnapshot{}, fmt.Errorf("%w: no records branch of %q", ErrAheadSnapshotUnreadable, slug)
			}
			return snapshot, nil
		},
		SetAheadOf: func(slugs []string) error {
			fixture.marks = append(fixture.marks, slugs)
			return nil
		},
		SnapshotWait: func() (time.Duration, error) { return time.Hour, nil },
		Now:          func() time.Time { return fixture.now },
	}
	fixture.session = &aheadSession{path: fixture.deps.VerdictPath, outcome: shedengine.Done}
	return fixture
}

// call runs one pass of the producer.
func (f *aheadFixture) call(t *testing.T) (shedengine.Outcome, shedengine.OutputPointer) {
	t.Helper()
	outcome, pointer, err := NewAheadCheck(NameAheadCheck, f.session, f.deps).Call(context.Background())
	if err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	return outcome, pointer
}

// record reads the plan-ahead record.
func (f *aheadFixture) record(t *testing.T) (PlanAheadRecord, bool) {
	t.Helper()
	record, found, err := ReadPlanAhead(f.deps.RecordPath, f.deps.RecordLockPath)
	if err != nil {
		t.Fatalf("ReadPlanAhead() error = %v", err)
	}
	return record, found
}

// aheadPlanSpec returns a one-card plan, approved or not.
func aheadPlanSpec(approved bool) plankit.Plan {
	return plankit.Plan{Approved: approved, Language: "none", Framing: "Framing.", Cards: []plankit.Card{{
		Number: 1, Slug: "only", ImpactSummary: "impact", Groups: []plankit.Group{{Label: "Prosa", Targets: []string{"README.md"}}},
	}}}
}

// aheadPlan returns the files of a one-card plan, whose overview has the flag of an earlier build's approval or not.
func aheadPlan(flagged bool) map[string][]byte {
	return plankit.Render(aheadPlanSpec(flagged))
}

func TestAheadCheck_Call(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a verdict record is removed with the mark, and every dependency landed leaves no record", func(t *testing.T) {
		t.Parallel()
		f := newAheadFixture(t)
		if err := UpdatePlanAhead(f.deps.RecordPath, f.deps.RecordLockPath, func(PlanAheadRecord, bool) (PlanAheadRecord, error) {
			return PlanAheadRecord{Verdict: AheadVerdictAhead, Dependencies: []PlanAheadDependency{{Slug: "a"}}}, nil
		}); err != nil {
			t.Fatalf("seed the record: %v", err)
		}
		f.depends = []AheadDependency{{Slug: "a", Landed: true}}

		outcome, _ := f.call(t)

		if _, found := f.record(t); outcome != shedengine.Done || found {
			t.Errorf("Call() = %v with a record found %v; want Done and no record", outcome, found)
		}
		if !reflect.DeepEqual(f.marks, [][]string{nil}) || f.session.calls != 0 || len(f.reads) != 0 {
			t.Errorf("marks %v, session calls %d, reads %v; want the mark cleared once, no session and no snapshot", f.marks, f.session.calls, f.reads)
		}
	})

	t.Run("a failed clear of the mark keeps the verdict record for the next call", func(t *testing.T) {
		t.Parallel()
		f := newAheadFixture(t)
		if err := UpdatePlanAhead(f.deps.RecordPath, f.deps.RecordLockPath, func(PlanAheadRecord, bool) (PlanAheadRecord, error) {
			return PlanAheadRecord{Verdict: AheadVerdictAhead, Dependencies: []PlanAheadDependency{{Slug: "a"}}}, nil
		}); err != nil {
			t.Fatalf("seed the record: %v", err)
		}
		f.depends = []AheadDependency{{Slug: "a", Landed: true}}
		clearMark := f.deps.SetAheadOf
		failed := false
		f.deps.SetAheadOf = func(slugs []string) error {
			if !failed {
				failed = true
				return errors.New("origin unreachable")
			}
			return clearMark(slugs)
		}

		_, _, err := NewAheadCheck(NameAheadCheck, f.session, f.deps).Call(context.Background())

		if record, _ := f.record(t); err == nil || record.Verdict != AheadVerdictAhead {
			t.Fatalf("Call() error = %v with the record %+v; want an error and the verdict kept", err, record)
		}
		outcome, _ := f.call(t)
		if _, found := f.record(t); outcome != shedengine.Done || found || !reflect.DeepEqual(f.marks, [][]string{nil}) {
			t.Errorf("next Call() = %v, record found %v, marks %v; want Done, no record and the mark cleared", outcome, found, f.marks)
		}
	})

	t.Run("a snapshot plan that does not parse yields, then waits naming the parse error", func(t *testing.T) {
		t.Parallel()
		f := newAheadFixture(t)
		f.depends = []AheadDependency{{Slug: "a", Planned: true}}
		plan := aheadPlan(true)
		delete(plan, "01-only.md")
		f.snapshots["a"] = AheadSnapshot{Tip: "tip-a", Plan: plan}

		if outcome, _ := f.call(t); outcome != shedengine.Yield {
			t.Fatalf("first Call() = %v; want Yield", outcome)
		}
		f.now = aheadStart.Add(time.Hour)
		outcome, _ := f.call(t)

		record, _ := f.record(t)
		if outcome != shedengine.Done || record.Verdict != AheadVerdictWait || len(record.Dependencies) != 1 {
			t.Fatalf("Call() past the wait = %v, record %+v; want Done with the verdict wait over a", outcome, record)
		}
		reason := record.Dependencies[0].Reason
		if !strings.HasPrefix(reason, "snapshot plan does not parse: ") || !strings.Contains(reason, "01-only.md") {
			t.Errorf("reason = %q; want the parse error naming the missing card file", reason)
		}
	})

	t.Run("a dependency that no longer counts as planned waits with no session", func(t *testing.T) {
		t.Parallel()
		f := newAheadFixture(t)
		f.depends = []AheadDependency{{Slug: "a", Planned: true}, {Slug: "b"}, {Slug: "c", Landed: true}}

		outcome, _ := f.call(t)

		record, _ := f.record(t)
		want := []PlanAheadDependency{{Slug: "a", Reason: aheadReasonNotJudged}, {Slug: "b", Reason: AheadReasonNotPlanned}}
		if outcome != shedengine.Done || record.Verdict != AheadVerdictWait || !reflect.DeepEqual(record.Dependencies, want) {
			t.Errorf("Call() = %v, record %+v; want Done with the verdict wait over %+v", outcome, record, want)
		}
		if !reflect.DeepEqual(f.marks, [][]string{{"a", "b"}}) || f.session.calls != 0 || len(f.reads) != 0 {
			t.Errorf("marks %v, session calls %d, reads %v; want the mark on a and b, no session and no snapshot", f.marks, f.session.calls, f.reads)
		}
	})

	t.Run("an unreadable records branch tip is Stuck naming the pull and the resume", func(t *testing.T) {
		t.Parallel()
		f := newAheadFixture(t)
		f.depends = []AheadDependency{{Slug: "a", Planned: true}}

		outcome, pointer := f.call(t)

		for _, want := range []string{`"a"`, `way forward: run "lym fabric pull" in the hub's prime worktree, then "lym loom resume"`} {
			if outcome != shedengine.Stuck || !strings.Contains(pointer.Reason, want) {
				t.Errorf("Call() = %v, %q; want Stuck with a reason holding %q", outcome, pointer.Reason, want)
			}
		}
		if f.session.calls != 0 || len(f.marks) != 0 {
			t.Errorf("session calls %d, marks %v; want neither", f.session.calls, f.marks)
		}
	})

	t.Run("an unapproved snapshot plan yields until the wait passes, then waits", func(t *testing.T) {
		t.Parallel()
		f := newAheadFixture(t)
		f.depends = []AheadDependency{{Slug: "a", Planned: true}, {Slug: "b", Planned: true}}
		// The flag in a's plan approves nothing, since a's run keeps the approval in a record; b's run is an earlier build's.
		f.snapshots["a"] = AheadSnapshot{Tip: "tip-a", Record: []byte("# a\n"), Plan: aheadPlan(true), Settled: true}
		f.snapshots["b"] = AheadSnapshot{Tip: "tip-b", Record: []byte("# b\n"), Plan: aheadPlan(true)}

		if outcome, _ := f.call(t); outcome != shedengine.Yield {
			t.Fatalf("first Call() = %v; want Yield", outcome)
		}
		record, _ := f.record(t)
		if !record.FirstYield.Equal(aheadStart) || !record.LastYield.Equal(aheadStart) {
			t.Errorf("record after the first yield = %+v; want FirstYield and LastYield both %v", record, aheadStart)
		}
		later := aheadStart.Add(59 * time.Minute)
		f.now = later
		if outcome, _ := f.call(t); outcome != shedengine.Yield {
			t.Fatalf("Call() before the wait passed = %v; want Yield", outcome)
		}
		record, _ = f.record(t)
		if !record.FirstYield.Equal(aheadStart) || !record.LastYield.Equal(later) || record.Verdict != "" || len(f.marks) != 0 {
			t.Errorf("record after the yields = %+v, marks %v; want FirstYield %v, LastYield %v and no mark", record, f.marks, aheadStart, later)
		}

		f.now = aheadStart.Add(time.Hour)
		outcome, _ := f.call(t)

		record, _ = f.record(t)
		want := []PlanAheadDependency{{Slug: "a", SourceTip: "tip-a", Reason: AheadReasonNotApproved}, {Slug: "b", SourceTip: "tip-b", Reason: aheadReasonNotJudged}}
		if outcome != shedengine.Done || record.Verdict != AheadVerdictWait || !reflect.DeepEqual(record.Dependencies, want) {
			t.Errorf("Call() past the wait = %v, record %+v; want Done with the verdict wait over %+v", outcome, record, want)
		}
		if f.session.calls != 0 || !reflect.DeepEqual(f.marks, [][]string{{"a", "b"}}) {
			t.Errorf("session calls %d, marks %v; want no session and the mark on a and b", f.session.calls, f.marks)
		}
	})

	t.Run("approved snapshots go to the session, whose verdict is recorded with the tips", func(t *testing.T) {
		t.Parallel()
		f := newAheadFixture(t)
		f.depends = []AheadDependency{{Slug: "a", Planned: true}}
		planDir := filepath.Join(t.TempDir(), "plan")
		plankit.Write(t, planDir, aheadPlanSpec(true))
		approval, err := os.ReadFile(planparser.ApprovalPath(planDir))
		if err != nil {
			t.Fatal(err)
		}
		f.snapshots["a"] = AheadSnapshot{Tip: "tip-a", Record: []byte("# a\n"), Plan: aheadPlan(false), Approval: approval, Settled: true}
		f.session.verdict = "verdict: ahead\nreasons:\n  a: its record settles every part this task builds on\n"

		outcome, pointer := f.call(t)

		record, _ := f.record(t)
		want := []PlanAheadDependency{{Slug: "a", SourceTip: "tip-a", Reason: "its record settles every part this task builds on"}}
		if outcome != shedengine.Done || pointer.Path != f.deps.RecordPath || record.Verdict != AheadVerdictAhead || !reflect.DeepEqual(record.Dependencies, want) {
			t.Errorf("Call() = %v, %q, record %+v; want Done at the record with the verdict ahead over %+v", outcome, pointer.Path, record, want)
		}
		snapshot := loomengine.AheadSnapshotDir(f.deps.SnapshotsDir, "a")
		if data, err := os.ReadFile(loomengine.AheadSnapshotRecord(snapshot)); err != nil || string(data) != "# a\n" {
			t.Errorf("snapshot record = %q, %v; want the dependency's record", data, err)
		}
		if _, err := os.Stat(filepath.Join(loomengine.AheadSnapshotPlanDir(snapshot), "00-overview.md")); err != nil {
			t.Errorf("snapshot plan overview: %v; want it written", err)
		}
		if f.session.calls != 1 || !reflect.DeepEqual(f.marks, [][]string{{"a"}}) {
			t.Errorf("session calls %d, marks %v; want one session and the mark on a", f.session.calls, f.marks)
		}
	})

	t.Run("a session that is not Done passes its outcome through and records nothing", func(t *testing.T) {
		t.Parallel()
		f := newAheadFixture(t)
		f.depends = []AheadDependency{{Slug: "a", Planned: true}}
		f.snapshots["a"] = AheadSnapshot{Tip: "tip-a", Plan: aheadPlan(true)}
		f.session.outcome = shedengine.Stuck

		outcome, _ := f.call(t)

		if _, found := f.record(t); outcome != shedengine.Stuck || found || len(f.marks) != 0 {
			t.Errorf("Call() = %v with a record found %v and marks %v; want Stuck, no record and no mark", outcome, found, f.marks)
		}
	})
}

func TestUpdatePlanAhead_KeepsAnUnknownKey(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	f := newAheadFixture(t)
	if err := os.MkdirAll(filepath.Dir(f.deps.RecordPath), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(f.deps.RecordPath, []byte(`{"first_yield":"2026-11-30T08:00:00Z","later_mark":{"by":"a newer binary"}}`), 0o644); err != nil {
		t.Fatalf("seed the record: %v", err)
	}

	err := UpdatePlanAhead(f.deps.RecordPath, f.deps.RecordLockPath, func(record PlanAheadRecord, _ bool) (PlanAheadRecord, error) {
		record.Verdict = AheadVerdictWait
		return record, nil
	})
	if err != nil {
		t.Fatalf("UpdatePlanAhead() error = %v", err)
	}

	data, err := os.ReadFile(f.deps.RecordPath)
	if err != nil {
		t.Fatalf("read the record: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode the record: %v", err)
	}
	if raw["verdict"] != AheadVerdictWait || raw["first_yield"] != "2026-11-30T08:00:00Z" || !reflect.DeepEqual(raw["later_mark"], map[string]any{"by": "a newer binary"}) {
		t.Errorf("record after the rewrite = %s; want the verdict set and first_yield and later_mark kept", data)
	}
}

func TestNewAheadVerdictGate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, tt := range []struct {
		name         string
		verdict      string
		wantPassed   bool
		wantFindings []string
	}{
		{name: "no verdict file", wantFindings: []string{"no verdict file is written", "way forward"}},
		{name: "an invalid verdict file", verdict: "verdict: ahead\nreasons: {a: x}\n", wantFindings: []string{`dependency "b" has no reason`}},
		{name: "a valid verdict file", verdict: "verdict: ahead\nreasons: {a: x, b: y}\n", wantPassed: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			snapshots := filepath.Join(root, "ahead")
			for _, slug := range []string{"a", "b"} {
				if err := os.MkdirAll(filepath.Join(snapshots, slug), 0o755); err != nil {
					t.Fatalf("MkdirAll: %v", err)
				}
			}
			verdictPath := filepath.Join(root, "ahead-verdict.yaml")
			if tt.verdict != "" {
				if err := os.WriteFile(verdictPath, []byte(tt.verdict), 0o644); err != nil {
					t.Fatalf("write the verdict file: %v", err)
				}
			}

			got, err := NewAheadVerdictGate(verdictPath, snapshots)()

			if err != nil || got.Passed != tt.wantPassed {
				t.Fatalf("gate() = %+v, %v; want Passed %v", got, err, tt.wantPassed)
			}
			for _, want := range tt.wantFindings {
				if !strings.Contains(got.Findings, want) {
					t.Errorf("gate() findings = %q; want them to hold %q", got.Findings, want)
				}
			}
		})
	}
}

func TestParseAheadVerdict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	slugs := []string{"a", "b"}
	for _, tt := range []struct {
		name    string
		data    string
		want    AheadVerdict
		wantErr []string
	}{
		{name: "a reason per dependency", data: "verdict: wait\nreasons:\n  a: open part\n  b: settled\n", want: AheadVerdict{Verdict: AheadVerdictWait, Reasons: map[string]string{"a": "open part", "b": "settled"}}},
		{name: "an unknown verdict", data: "verdict: maybe\nreasons: {a: x, b: y}\n", wantErr: []string{`verdict is "maybe"`, "way forward"}},
		{name: "a dependency with no reason", data: "verdict: ahead\nreasons: {a: x, b: \" \"}\n", wantErr: []string{`dependency "b" has no reason`}},
		{name: "a reason for a dependency with no snapshot", data: "verdict: ahead\nreasons: {a: x, b: y, c: z}\n", wantErr: []string{`dependency "c" has no snapshot`}},
		{name: "an unknown key", data: "verdict: ahead\nreasons: {a: x, b: y}\nconfidence: high\n", wantErr: []string{"does not parse", "the keys verdict and reasons only"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseAheadVerdict([]byte(tt.data), slugs)
			if len(tt.wantErr) == 0 {
				if err != nil || !reflect.DeepEqual(got, tt.want) {
					t.Errorf("ParseAheadVerdict() = %+v, %v; want %+v", got, err, tt.want)
				}
				return
			}
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("ParseAheadVerdict() error = %v; want it to hold %q", err, want)
				}
			}
		})
	}
}
