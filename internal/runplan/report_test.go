// report_test.go covers the batch report's optional journal and reads: absent, carried through a round-trip,
// and a reads entry that lacks a field dropped.
// Tier 0: no git, only t.TempDir().

package runplan_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReport_JournalAndReadsAreOptional(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		journal string
		reads   []runplan.ReportRead
	}{
		{"Absent", "", nil},
		{
			"Present",
			"built the parser; renamed one helper",
			[]runplan.ReportRead{
				{Path: "internal/a/a.go", Lines: "10-40", Holds: "the parser's entry point"},
				{Path: "internal/a/doc.go", Holds: "the package doc"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), runplan.ReportFileName(1, "journal"))
			want := &runplan.Report{Status: runplan.ReportStatusOK, HeadSHA: "abc123", Journal: tt.journal, Reads: tt.reads}
			data, err := yaml.Marshal(want)
			if err != nil {
				t.Fatalf("marshal report: %v", err)
			}
			if err := os.WriteFile(path, data, 0o644); err != nil {
				t.Fatalf("write report: %v", err)
			}
			got, err := runplan.ParseReport(path)
			if err != nil {
				t.Fatalf("ParseReport() error = %v; want nil", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("ParseReport() = %+v; want %+v", got, want)
			}
		})
	}
}

// TestParseReport_ReadsAPlainFreeTextValueHoldingAColon proves a prose field an attempt left unquoted still parses.
// A value holding `: ` reads as a nested mapping in YAML, and the report is read as the text the attempt meant.
// A report broken otherwise is still refused.
func TestParseReport_ReadsAPlainFreeTextValueHoldingAColon(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		body    string
		want    *runplan.Report
		wantErr bool
	}{
		{
			name: "NeedHoldingAColon",
			body: "status: NEEDS_PARENT\nhead_sha: abc123\nneed: add the tier: tier2 to gate.yaml, then resume\n",
			want: &runplan.Report{Status: runplan.ReportStatusNeedsParent, HeadSHA: "abc123", Need: `add the tier: tier2 to gate.yaml, then resume`},
		},
		{
			name: "RenameReasonAndReadHoldsHoldingAColon",
			body: "status: OK\nhead_sha: abc123\nrenames:\n  - old: a#Old\n    new: a#New\n    reason: collides with a#Old: the existing helper \"x\"\n" +
				"reads:\n  - path: a/a.go\n    holds: the parser: its entry point\n",
			want: &runplan.Report{
				Status: runplan.ReportStatusOK, HeadSHA: "abc123",
				Renames: []runplan.ReportRename{{Old: "a#Old", New: "a#New", Reason: `collides with a#Old: the existing helper "x"`}},
				Reads:   []runplan.ReportRead{{Path: "a/a.go", Holds: "the parser: its entry point"}},
			},
		},
		{
			name: "SignaturesHoldingAColon",
			body: "status: OK\nhead_sha: abc123\nsignature_changes:\n  - target: a#f\n    declared: def f(x: int)\n    built: def f(x: int) -> str: ...\n    reason: needs the value\n",
			want: &runplan.Report{
				Status: runplan.ReportStatusOK, HeadSHA: "abc123",
				SignatureChanges: []runplan.ReportSignatureChange{{Target: "a#f", Declared: "def f(x: int)", Built: "def f(x: int) -> str: ...", Reason: "needs the value"}},
			},
		},
		{
			name: "BlockScalarLinesKeptAsWritten",
			body: "status: NEEDS_PARENT\nhead_sha: abc123\njournal: |\n  reason: a: b\n\n  need: c: d\nneed: add the tier: tier2\n",
			want: &runplan.Report{Status: runplan.ReportStatusNeedsParent, HeadSHA: "abc123", Journal: "reason: a: b\n\nneed: c: d\n", Need: "add the tier: tier2"},
		},
		{
			name:    "BrokenOtherwise",
			body:    "status: OK\nhead_sha: abc123\nneed: a: b\n  bad: indent\n",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), runplan.ReportFileName(1, "colon"))
			if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
				t.Fatalf("write report: %v", err)
			}
			got, err := runplan.ParseReport(path)
			if tt.wantErr {
				if err == nil {
					t.Errorf("ParseReport() = %+v; want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseReport() error = %v; want nil", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseReport() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestParseReport_DropsAReadsEntryLackingAField(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		entry string
	}{
		{"NoPath", "  - holds: the parser\n"},
		{"NoHolds", "  - path: internal/a/a.go\n    lines: 1-9\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), runplan.ReportFileName(1, "reads"))
			body := "status: OK\nhead_sha: abc123\nreads:\n" + tt.entry + "  - path: internal/a/doc.go\n    holds: the package doc\n"
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatalf("write report: %v", err)
			}
			got, err := runplan.ParseReport(path)
			if err != nil {
				t.Fatalf("ParseReport() error = %v; want nil", err)
			}
			want := []runplan.ReportRead{{Path: "internal/a/doc.go", Holds: "the package doc"}}
			if !reflect.DeepEqual(got.Reads, want) {
				t.Errorf("ParseReport() reads = %+v; want the complete entry alone %+v", got.Reads, want)
			}
		})
	}
}
