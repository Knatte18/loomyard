// aheadalign_test.go covers the ahead-align fixer's report parser and report check.
// It also covers the session table over the shipped stencils.
// It also covers the session loop over the fake seat runner.

package landingshed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"gopkg.in/yaml.v3"
)

// TestParseRealignReport covers a report that parses, an unknown key, and each defect the parser refuses.
func TestParseRealignReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// data is the report's content; absent leaves no file.
		data    string
		absent  bool
		want    RealignReport
		wantErr string
	}{
		{
			name: "entries with an unknown key parse",
			data: "entries:\n  - title: T\n    decision: D\n    rationale: R\n    cards: [api-client]\n    findings: [F1]\n    later: kept out\n",
			want: RealignReport{Entries: []RealignEntry{{Title: "T", Decision: "D", Rationale: "R", Cards: []string{"api-client"}, Findings: []string{"F1"}}}},
		},
		{name: "no entries parse", data: "entries: []\n", want: RealignReport{Entries: []RealignEntry{}}},
		{name: "an absent report", absent: true, wantErr: "no re-align report at"},
		{name: "bytes that are not YAML", data: "entries: [", wantErr: "does not parse as YAML"},
		{name: "an empty rationale", data: "entries:\n  - title: T\n    decision: D\n", wantErr: "entry 1 of the re-align report"},
		{name: "a title holding a line break", data: "entries:\n  - title: \"T\\nU\"\n    decision: D\n    rationale: R\n", wantErr: "holding a line break"},
		{name: "two entries sharing a title", data: "entries:\n  - {title: T, decision: D, rationale: R}\n  - {title: T, decision: E, rationale: S}\n", wantErr: `entries 1 and 2 of the re-align report`},
		{name: "an empty card name", data: "entries:\n  - {title: T, decision: D, rationale: R, cards: [\"\"]}\n", wantErr: "names an empty card"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "report.yaml")
			if !tt.absent {
				if err := os.WriteFile(path, []byte(tt.data), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			got, err := ParseRealignReport(path)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("ParseRealignReport() error = %v; want one naming %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseRealignReport() = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

// TestCheckRealignReport covers a report covering every finding, an uncovered finding that names no card,
// and an entry naming a finding the findings file lacks.
func TestCheckRealignReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	findings := []RealignFinding{{ID: "F1", Card: "api-client", Text: "path-missing/2[blocking]: x"}, {ID: "F2", Text: "glyph-not-found[blocking]: y"}}
	tests := []struct {
		name    string
		report  RealignReport
		wantIn  []string
		wantNil bool
	}{
		{
			name:    "every finding covered passes",
			report:  RealignReport{Entries: []RealignEntry{{Title: "A", Findings: []string{"F1"}}, {Title: "B", Findings: []string{"F2"}}}},
			wantNil: true,
		},
		{
			name:   "a finding naming no card that no entry covers",
			report: RealignReport{Entries: []RealignEntry{{Title: "A", Cards: []string{"api-client"}, Findings: []string{"F1"}}}},
			wantIn: []string{"no entry covers the finding F2", "glyph-not-found"},
		},
		{
			name:   "an entry naming an unknown finding",
			report: RealignReport{Entries: []RealignEntry{{Title: "A", Findings: []string{"F1", "F2", "F9"}}}},
			wantIn: []string{`entry 1 ("A") names the finding "F9"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			problems := CheckRealignReport(tt.report, findings)
			if tt.wantNil {
				if problems != nil {
					t.Errorf("CheckRealignReport() = %q; want none", problems)
				}
				return
			}
			joined := strings.Join(problems, "\n")
			for _, want := range tt.wantIn {
				if !strings.Contains(joined, want) {
					t.Errorf("CheckRealignReport() = %q; want it to name %q", problems, want)
				}
			}
		})
	}
}

// newAheadAlignTableInputs returns table inputs over the shipped stencils seeded into a temp directory.
func newAheadAlignTableInputs(t *testing.T) AheadAlignTableInputs {
	t.Helper()
	stencilsDir := t.TempDir()
	stencilkit.SeedInto(t, stencilsDir)
	return AheadAlignTableInputs{
		StencilsDir:        stencilsDir,
		DecisionRecordPath: "/x/decision-record.md",
		MergeRecordPath:    "/x/merge-record.yaml",
		PlanDir:            "/x/plan",
		SnapshotsDir:       "/x/ahead",
		FindingsPath:       "/x/findings.yaml",
		ReportPath:         "/x/report.yaml",
		FromTip:            "from123",
		MergedTip:          "merged456",
		LandingCommits:     "dep-a: abc123",
		TaskBranch:         "task-branch",
		ParentBranch:       "parent-branch",
		Slug:               "my-slug",
	}
}

// TestAheadAlignTable covers the session's one lead, its prompt's values, an empty required input and a missing stencil.
func TestAheadAlignTable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	cfg := Config{Fixer: "claude:opus[effort=high]", FixerTimeoutMin: 9}

	t.Run("one lead whose one output is the report", func(t *testing.T) {
		t.Parallel()
		in := newAheadAlignTableInputs(t)

		table, err := AheadAlignTable(in, cfg, modelspec.Registry{})

		if err != nil {
			t.Fatalf("AheadAlignTable() error = %v", err)
		}
		if err := table.Validate(in.StencilsDir, ""); err != nil {
			t.Fatalf("table.Validate() = %v; want nil", err)
		}
		lead := table.Chair()
		if table.RolePrefix != aheadAlignRole || table.Segment != segmentcolor.Landing || len(table.Seats) != 1 {
			t.Errorf("role prefix/segment/seats = %q/%q/%d; want %q/%q/1", table.RolePrefix, table.Segment, len(table.Seats), aheadAlignRole, segmentcolor.Landing)
		}
		if !slices.Equal(lead.Outputs, []string{in.ReportPath}) || lead.Model != "opus" {
			t.Errorf("lead outputs/model = %v/%q; want [%s]/opus", lead.Outputs, lead.Model, in.ReportPath)
		}
		for key, want := range map[string]string{"mode": "ahead-align", "findings_path": in.FindingsPath, "landing_commits": in.LandingCommits, "snapshots_dir": in.SnapshotsDir} {
			if table.Values[key] != want {
				t.Errorf("table value %q = %q; want %q", key, table.Values[key], want)
			}
		}
	})

	t.Run("an empty required input is refused by name", func(t *testing.T) {
		t.Parallel()
		in := newAheadAlignTableInputs(t)
		in.FindingsPath = ""
		if _, err := AheadAlignTable(in, cfg, modelspec.Registry{}); err == nil || !strings.Contains(err.Error(), "FindingsPath") {
			t.Errorf("AheadAlignTable() error = %v; want one naming FindingsPath", err)
		}
	})

	t.Run("a missing stencil is refused by name", func(t *testing.T) {
		t.Parallel()
		in := newAheadAlignTableInputs(t)
		if err := os.Remove(filepath.Join(in.StencilsDir, "landing", aheadAlignStencilName+".md")); err != nil {
			t.Fatal(err)
		}
		if _, err := AheadAlignTable(in, cfg, modelspec.Registry{}); err == nil || !strings.Contains(err.Error(), aheadAlignStencilName) {
			t.Errorf("AheadAlignTable() error = %v; want one naming the stencil", err)
		}
	})
}

// aheadAlignFixture is one ahead-align run's deps over temp directories and the fake seat runner.
type aheadAlignFixture struct {
	deps  Deps
	seats *fakeFixerSeats
	in    AheadAlignInputs
}

// newAheadAlignFixture returns a fixture whose row is at entry 1 and whose findings are one finding, F1.
func newAheadAlignFixture(t *testing.T) *aheadAlignFixture {
	t.Helper()
	stencilsDir := t.TempDir()
	stencilkit.SeedInto(t, stencilsDir)
	seats := &fakeFixerSeats{}
	return &aheadAlignFixture{
		seats: seats,
		deps: Deps{
			FixerSeats:         seats,
			ScratchDir:         t.TempDir(),
			RecordsDir:         t.TempDir(),
			StencilsDir:        stencilsDir,
			DecisionRecordPath: "/x/decision-record.md",
			MergeRecordPath:    "/x/merge-record.yaml",
			TaskBranch:         "task",
			ParentBranch:       "parent",
			Slug:               "slug",
			Config:             Config{Fixer: "claude:opus[effort=high]", FixerTimeoutMin: 9},
			RowEntry:           func(string) (int, error) { return 1, nil },
		},
		in: AheadAlignInputs{
			Row: "Dependency-Await", SnapshotsDir: "/x/ahead", FromTip: "from", MergedTip: "merged", LandingCommits: "dep: abc",
			Findings: []RealignFinding{{ID: "F1", Text: "glyph-not-found[blocking]: y"}},
		},
	}
}

// reportPath is the report file the run's session writes.
func (f *aheadAlignFixture) reportPath() string {
	return filepath.Join(f.deps.ScratchDir, f.in.Row+"-ahead-align-report.yaml")
}

// writeReport returns a turn that writes content as the report.
func (f *aheadAlignFixture) writeReport(t *testing.T, content string) func() {
	return func() {
		if err := os.WriteFile(f.reportPath(), []byte(content), 0o644); err != nil {
			t.Error(err)
		}
	}
}

// attempts reads the row's attempt record, reporting whether it exists.
func (f *aheadAlignFixture) attempts(t *testing.T) (FixerAttempts, bool) {
	t.Helper()
	path := FixerAttemptsPath(f.deps.RecordsDir, f.in.Row)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return FixerAttempts{}, false
	}
	rec, err := ReadFixerAttempts(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	return rec, true
}

// TestRunAheadAlign covers a report that passes after a re-prompt and a session whose turns run out.
// It also covers a resume over spent or partly spent turns and a session that did not start.
// It also covers the findings file the session reads, a stale report and an attempt record that does not decode.
// It also checks that another row's attempt record is left alone.
func TestRunAheadAlign(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const covering = "entries:\n  - {title: Follow the landed client, decision: D, rationale: R, cards: [api-client], findings: [F1]}\n"

	t.Run("a report that passes after one re-prompt is returned and the record removed", func(t *testing.T) {
		t.Parallel()
		f := newAheadAlignFixture(t)
		f.seats.turns = []func(){f.writeReport(t, "entries: []\n"), f.writeReport(t, covering)}

		outcome, err := RunAheadAlign(context.Background(), f.deps, f.in)

		if err != nil || outcome.Failure != "" {
			t.Fatalf("RunAheadAlign() = %+v, %v; want a report", outcome, err)
		}
		want := []RealignEntry{{Title: "Follow the landed client", Decision: "D", Rationale: "R", Cards: []string{"api-client"}, Findings: []string{"F1"}}}
		if !reflect.DeepEqual(outcome.Report.Entries, want) || outcome.ReportPath != f.reportPath() {
			t.Errorf("RunAheadAlign() report = %+v at %q; want %+v at %q", outcome.Report.Entries, outcome.ReportPath, want, f.reportPath())
		}
		if len(f.seats.findings) != 1 || !strings.Contains(f.seats.findings[0], "no entry covers the finding F1") {
			t.Errorf("re-prompts = %q; want one naming the uncovered finding", f.seats.findings)
		}
		if _, found := f.attempts(t); found {
			t.Error("attempt record left after a passing report; want it removed")
		}
		var written realignFindingsFile
		data, err := os.ReadFile(filepath.Join(f.deps.ScratchDir, f.in.Row+"-ahead-align-findings.yaml"))
		if err != nil || yaml.Unmarshal(data, &written) != nil || !reflect.DeepEqual(written.Findings, f.in.Findings) {
			t.Errorf("findings file = %q, %v; want the findings told", data, err)
		}
	})

	t.Run("a session whose turns run out is a failure naming the report and the last check", func(t *testing.T) {
		t.Parallel()
		f := newAheadAlignFixture(t)

		outcome, err := RunAheadAlign(context.Background(), f.deps, f.in)

		if err != nil {
			t.Fatalf("RunAheadAlign() error = %v", err)
		}
		for _, want := range []string{"gave no re-align report that passes", "no re-align report at", f.reportPath()} {
			if !strings.Contains(outcome.Failure, want) {
				t.Errorf("RunAheadAlign() failure = %q; want it to name %q", outcome.Failure, want)
			}
		}
		if rec, _ := f.attempts(t); rec.Spent != aheadAlignTurns || f.seats.turnsRun != aheadAlignTurns {
			t.Errorf("spent %d turns over %d run; want %d", rec.Spent, f.seats.turnsRun, aheadAlignTurns)
		}
	})

	t.Run("a call over spent turns starts a fresh session", func(t *testing.T) {
		t.Parallel()
		f := newAheadAlignFixture(t)
		if err := WriteFixerAttempts(FixerAttemptsPath(f.deps.RecordsDir, f.in.Row), FixerAttempts{Entry: 1, Spent: aheadAlignTurns}); err != nil {
			t.Fatal(err)
		}
		f.seats.turns = []func(){f.writeReport(t, covering)}

		outcome, err := RunAheadAlign(context.Background(), f.deps, f.in)

		if err != nil || outcome.Failure != "" || f.seats.tables[0].Gate[0].Attempts != aheadAlignTurns {
			t.Errorf("RunAheadAlign() = %+v, %v with %d attempts; want a report from a session of %d turns", outcome, err, f.seats.tables[0].Gate[0].Attempts, aheadAlignTurns)
		}
	})

	t.Run("another row's attempt record is neither read nor spent", func(t *testing.T) {
		t.Parallel()
		f := newAheadAlignFixture(t)
		other := FixerAttemptsPath(f.deps.RecordsDir, "Parent-Align")
		if err := WriteFixerAttempts(other, FixerAttempts{Entry: 1, Spent: 2}); err != nil {
			t.Fatal(err)
		}
		f.seats.turns = []func(){f.writeReport(t, covering)}

		outcome, err := RunAheadAlign(context.Background(), f.deps, f.in)

		if err != nil || outcome.Failure != "" || f.seats.tables[0].Gate[0].Attempts != aheadAlignTurns {
			t.Fatalf("RunAheadAlign() = %+v, %v; want a report from a session of %d turns", outcome, err, aheadAlignTurns)
		}
		if rec, err := ReadFixerAttempts(other, 1); err != nil || rec.Spent != 2 {
			t.Errorf("Parent-Align record = %+v, %v; want it still at 2 spent", rec, err)
		}
	})

	t.Run("a partly spent record leaves the session the turns that are left", func(t *testing.T) {
		t.Parallel()
		f := newAheadAlignFixture(t)
		if err := WriteFixerAttempts(FixerAttemptsPath(f.deps.RecordsDir, f.in.Row), FixerAttempts{Entry: 1, Spent: 1}); err != nil {
			t.Fatal(err)
		}

		if _, err := RunAheadAlign(context.Background(), f.deps, f.in); err != nil {
			t.Fatalf("RunAheadAlign() error = %v", err)
		}

		if got := f.seats.tables[0].Gate[0].Attempts; got != 2 {
			t.Errorf("gate attempts = %d; want 2", got)
		}
		if rec, _ := f.attempts(t); rec.Spent != aheadAlignTurns {
			t.Errorf("spent = %d; want %d", rec.Spent, aheadAlignTurns)
		}
	})

	t.Run("a stale report is archived before the session starts", func(t *testing.T) {
		t.Parallel()
		f := newAheadAlignFixture(t)
		f.writeReport(t, covering)()
		f.seats.turns = []func(){func() {}, f.writeReport(t, covering)}

		outcome, err := RunAheadAlign(context.Background(), f.deps, f.in)

		if err != nil || outcome.Failure != "" {
			t.Fatalf("RunAheadAlign() = %+v, %v; want a report", outcome, err)
		}
		if len(f.seats.findings) != 1 || !strings.Contains(f.seats.findings[0], "no re-align report at") {
			t.Errorf("re-prompts = %q; want the first check to find no report", f.seats.findings)
		}
		archived, err := filepath.Glob(filepath.Join(f.deps.ScratchDir, f.in.Row+"-ahead-align-report-*.yaml"))
		if err != nil || len(archived) != 1 {
			t.Fatalf("archived reports = %v, %v; want one", archived, err)
		}
		if data, err := os.ReadFile(archived[0]); err != nil || string(data) != covering {
			t.Errorf("archived report = %q, %v; want the stale one", data, err)
		}
	})

	t.Run("an attempt record that does not decode halts with its own way forward", func(t *testing.T) {
		t.Parallel()
		f := newAheadAlignFixture(t)
		path := FixerAttemptsPath(f.deps.RecordsDir, f.in.Row)
		if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}

		outcome, err := RunAheadAlign(context.Background(), f.deps, f.in)

		if err != nil || outcome.Failure != "" || !strings.Contains(outcome.Halt, "way forward: remove "+path) {
			t.Errorf("RunAheadAlign() = %+v, %v; want a Halt naming how to remove %s", outcome, err, path)
		}
		if len(f.seats.tables) != 0 {
			t.Errorf("sessions run = %d; want none", len(f.seats.tables))
		}
	})

	t.Run("a session that did not start is transient and takes its charge back", func(t *testing.T) {
		t.Parallel()
		f := newAheadAlignFixture(t)
		f.seats.startErr = shuttleengine.ErrNotStarted

		_, err := RunAheadAlign(context.Background(), f.deps, f.in)

		if shedengine.TransientOf(err) != shedengine.TransientAgentStart {
			t.Errorf("RunAheadAlign() error = %v; want one marked %q", err, shedengine.TransientAgentStart)
		}
		if rec, _ := f.attempts(t); rec.Spent != 0 {
			t.Errorf("spent = %d; want the charge taken back", rec.Spent)
		}
	})
}
