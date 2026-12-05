// reviewseat_test.go — tier0 unit tests for the reviewer's report gate, the lead's review entry and the reset.

package reviewseat_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reviewseat"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The verdict lines and the seat name the tests' review uses.
const (
	approved = "# Test review: approved"
	findings = "# Test review: findings"
	seatName = "review"
	stem     = "test-review"
)

func TestGateEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const report = findings + "\n\n- \"Run lym loom resume.\" names lym.\n"
	const preamble = "A reviewer read your product."
	released := time.Date(2026, 8, 15, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// ending is the end marker's text; empty leaves no marker.
		ending string
		// report is the report's text; empty leaves no report.
		report string
		// markerIsDir and reportIsDir put a directory where the file would stand, so it cannot be read.
		markerIsDir, reportIsDir bool
		// reviewDirIsFile puts a file where the review directory would stand, so nothing in it can be written.
		reviewDirIsFile bool
		// undelivered leaves a failed call's findings unreported as delivered.
		undelivered bool
		// at is the time since the first call at which each call is made; a call past its end is made at the first call's time.
		at []time.Duration
		// rebuild builds the entry again before each call, as a re-attached run does.
		rebuild bool
		// reset resets the table's review before the last call, as a fresh spawn does.
		reset bool
		// want is the verdict of each call in turn: passed, pending, failed or error.
		want []string
	}{
		{name: "AMissingMarkerHoldsTheTurnEnd", want: []string{"pending", "pending"}},
		{name: "AReviewPastItsTimeOfUnbrokenWaitingPasses", at: []time.Duration{0, 89 * time.Second, 90 * time.Second}, want: []string{"pending", "pending", "passed"}},
		{name: "ALongGapBetweenChecksStartsTheTimeOver", at: []time.Duration{0, time.Hour, time.Hour + 89*time.Second}, want: []string{"pending", "pending", "pending"}},
		{name: "UndeliveredFindingsAreOfferedAgain", ending: "done", report: report, undelivered: true, want: []string{"failed", "failed"}},
		{name: "AnUnwritableReadyRecordIsAnError", reviewDirIsFile: true, want: []string{"error"}},
		{name: "AReviewThatDidNotFinishPasses", ending: "timeout", report: report, want: []string{"passed"}},
		{name: "AnApprovingReviewPasses", ending: "done", report: approved + "\n", want: []string{"passed"}},
		{name: "FindingsGoToTheLeadOnceThenPass", ending: "done", report: report, want: []string{"failed", "passed"}},
		{name: "AnEntryBuiltAgainDoesNotSendTheFindingsAgain", ending: "done", report: report, rebuild: true, want: []string{"failed", "passed"}},
		{name: "AResetReviewSendsItsFindingsAgain", ending: "done", report: report, reset: true, want: []string{"failed", "failed"}},
		{name: "ADoneReviewWithNoReportPasses", ending: "done", want: []string{"passed"}},
		{name: "AnUnreadableEndMarkerIsAnError", markerIsDir: true, want: []string{"error"}},
		{name: "AnUnreadableReportIsAnError", ending: "done", reportIsDir: true, want: []string{"error"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reviewDir := t.TempDir()
			if tt.reviewDirIsFile {
				reviewDir = filepath.Join(reviewDir, "file")
				writeFile(t, reviewDir, "x")
			}
			files := reviewseat.FilesIn(reviewDir, stem)
			if tt.ending != "" {
				writeFile(t, files.Marker, tt.ending+"\n")
			}
			if tt.report != "" {
				writeFile(t, files.Report, tt.report)
			}
			for path, isDir := range map[string]bool{files.Marker: tt.markerIsDir, files.Report: tt.reportIsDir} {
				if !isDir {
					continue
				}
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatalf("Mkdir(%q) = %v; want nil", path, err)
				}
			}
			now := released
			build := func() shuttleengine.GateEntry {
				return reviewseat.GateEntry(reviewseat.Review{
					Name:       "Test-Review",
					Files:      files,
					Approved:   approved,
					Preamble:   preamble,
					Timeout:    90 * time.Second,
					TimeoutKey: "test.review_timeout_min",
					Now:        func() time.Time { return now },
				})
			}
			entry := build()
			if entry.Name != "Test-Review" || !entry.PassOnCap || entry.Attempts != 2 {
				t.Errorf("GateEntry() name/pass-on-cap/attempts = %q/%v/%d; want Test-Review/true/2", entry.Name, entry.PassOnCap, entry.Attempts)
			}
			for i, want := range tt.want {
				if i < len(tt.at) {
					now = released.Add(tt.at[i])
				}
				if tt.rebuild {
					entry = build()
				}
				if tt.reset && i == len(tt.want)-1 {
					table := seatengine.Table{Seats: []seatengine.Seat{{Name: seatName, EndMarker: files.Marker}}}
					if err := reviewseat.ResetTable(table, seatName, stem); err != nil {
						t.Fatalf("ResetTable() = %v; want nil", err)
					}
				}
				result, err := entry.Gate()
				if want == "error" {
					if err == nil {
						t.Errorf("call %d: Gate() = %+v, nil; want an error", i, result)
					}
					continue
				}
				if err != nil {
					t.Fatalf("call %d: Gate() = _, %v; want nil error", i, err)
				}
				if got := gateVerdict(result); got != want {
					t.Errorf("call %d: Gate() verdict = %s; want %s (%+v)", i, got, want, result)
				}
				if want == "failed" && (!result.WriterOnly || result.Findings != preamble+"\n\n"+report) {
					t.Errorf("call %d: Gate() = %+v; want a writer-only failure of the preamble and the report", i, result)
				}
				if result.Reprompted != nil && !tt.undelivered {
					result.Reprompted.RecordReprompt()
				}
			}
			if _, err := os.Stat(files.Ready); !tt.reviewDirIsFile && err != nil {
				t.Errorf("Stat(%q) = %v; want the record that releases the reviewer", files.Ready, err)
			}
			final, err := entry.Final()
			if err != nil || !final.Passed {
				t.Errorf("Final() = %+v, %v; want passed", final, err)
			}
		})
	}
}

func TestResetTable_AnUnremovableRecordIsAnError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	files := reviewseat.FilesIn(t.TempDir(), stem)
	// A directory holding a file cannot be removed by one remove call.
	writeFile(t, filepath.Join(files.Ready, "held"), "x")
	table := seatengine.Table{Seats: []seatengine.Seat{{Name: seatName, EndMarker: files.Marker}}}
	if err := reviewseat.ResetTable(table, seatName, stem); err == nil {
		t.Error("ResetTable() = nil; want an error naming the record it could not remove")
	}
}

func TestReportGate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// report is the report's text; empty leaves no report.
		report     string
		wantPassed bool
		wantErr    bool
	}{
		{name: "Approved", report: "\n" + approved + "\n", wantPassed: true},
		{name: "Findings", report: findings + "\n\n- one\n", wantPassed: true},
		{name: "NoVerdictLine", report: "# Review\n\n- one\n"},
		{name: "NoReport", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			report := filepath.Join(t.TempDir(), stem+".md")
			if tt.report != "" {
				writeFile(t, report, tt.report)
			}
			result, err := reviewseat.ReportGate(report, reviewseat.Verdicts{Approved: approved, Findings: findings})()
			if (err != nil) != tt.wantErr || result.Passed != tt.wantPassed {
				t.Errorf("ReportGate()() = %+v, %v; want passed %v, error %v", result, err, tt.wantPassed, tt.wantErr)
			}
			if !tt.wantPassed && !tt.wantErr && !strings.Contains(result.Findings, approved) {
				t.Errorf("ReportGate()() findings = %q; want them to name the verdict lines", result.Findings)
			}
		})
	}
}

// gateVerdict names a gate result's verdict: passed, pending or failed.
func gateVerdict(result shuttleengine.GateResult) string {
	switch {
	case result.Passed:
		return "passed"
	case result.Pending:
		return "pending"
	}
	return "failed"
}

// writeFile writes content at path, creating its directory.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}
