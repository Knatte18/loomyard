// report_test.go covers the batch report's optional journal and reads: absent, carried through a round-trip,
// and a reads entry that lacks a field dropped.
// Tier 0: no git, only t.TempDir().

package runplan_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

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
			if err := runplan.WriteReport(path, want); err != nil {
				t.Fatalf("WriteReport() error = %v; want nil", err)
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
