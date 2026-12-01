// report_test.go covers Report's round-trip through WriteReport->ParseReport.
// It covers every status, and a renames list and a batch gate result carried into the digest.
// It also covers ParseReport's strict-decode rejections.
// Those cover an unknown key, a missing head_sha, an unrecognized status, and a need missing or misplaced.
// They also cover a malformed rename, a malformed batch gate, malformed YAML, an empty file and a missing file.
// Tier 1: no git, only t.TempDir().

package websterengine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReport_RoundTrip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		number   int
		slug     string
		wantFile string
		want     *Report
	}{
		{
			name:     "OK",
			number:   1,
			slug:     "slug",
			wantFile: "01-slug.yaml",
			want:     &Report{Status: ReportStatusOK, HeadSHA: "abc123"},
		},
		{
			name:     "FAILED",
			number:   3,
			slug:     "some-slug",
			wantFile: "03-some-slug.yaml",
			want:     &Report{Status: ReportStatusFailed, HeadSHA: "def456"},
		},
		{
			name:     "NEEDS_PARENT with its need",
			number:   4,
			slug:     "needs",
			wantFile: "04-needs.yaml",
			want:     &Report{Status: ReportStatusNeedsParent, HeadSHA: "fed789", Need: "raise the hub's tier 2 timeout in gate.yaml", BatchGate: &ReportBatchGate{Result: BatchGateResultFailed}},
		},
		{
			name:     "OK with renames",
			number:   6,
			slug:     "renames",
			wantFile: "06-renames.yaml",
			want: &Report{
				Status:  ReportStatusOK,
				HeadSHA: "abc123",
				Renames: []ReportRename{{Old: "internal/gatecli#runGuardStep", New: "internal/gatecli#guardStepRun", Reason: "runGuardStep collides with an existing method"}},
			},
		},
		{
			name:     "OK with signature changes",
			number:   10,
			slug:     "signatures",
			wantFile: "10-signatures.yaml",
			want: &Report{
				Status:  ReportStatusOK,
				HeadSHA: "abc123",
				SignatureChanges: []ReportSignatureChange{{
					Target: "internal/fabriccore#PlanClone", Declared: "func PlanClone(s Snapshot) []Action",
					Built: "func PlanClone(s Snapshot) ([]Action, CloneTarget)", Reason: "the caller needs the resolved target",
				}},
			},
		},
		{
			name:     "OK over a batch gate red on unrelated failures",
			number:   7,
			slug:     "red-gate",
			wantFile: "07-red-gate.yaml",
			want: &Report{
				Status:    ReportStatusOK,
				HeadSHA:   "abc123",
				BatchGate: &ReportBatchGate{Result: BatchGateResultFailed, Unrelated: []string{"internal/gitkit TestClone: a clone timeout in a package no card touches"}},
			},
		},
		{
			name:     "FAILED with a failed batch gate and no unrelated failure",
			number:   8,
			slug:     "own-failure",
			wantFile: "08-own-failure.yaml",
			want:     &Report{Status: ReportStatusFailed, HeadSHA: "def456", BatchGate: &ReportBatchGate{Result: BatchGateResultFailed}},
		},
		{
			name:     "OK with a passed batch gate",
			number:   9,
			slug:     "green-gate",
			wantFile: "09-green-gate.yaml",
			want:     &Report{Status: ReportStatusOK, HeadSHA: "abc123", BatchGate: &ReportBatchGate{Result: BatchGateResultPassed}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fileName := ReportFileName(tt.number, tt.slug)
			if fileName != tt.wantFile {
				t.Errorf("ReportFileName(%d, %q) = %q; want %q", tt.number, tt.slug, fileName, tt.wantFile)
			}
			path := filepath.Join(t.TempDir(), fileName)

			if err := WriteReport(path, tt.want); err != nil {
				t.Fatalf("WriteReport() error = %v; want nil", err)
			}

			got, err := ParseReport(path)
			if err != nil {
				t.Fatalf("ParseReport() error = %v; want nil", err)
			}
			if got.Status != tt.want.Status {
				t.Errorf("Status = %q; want %q", got.Status, tt.want.Status)
			}
			if got.HeadSHA != tt.want.HeadSHA {
				t.Errorf("HeadSHA = %q; want %q", got.HeadSHA, tt.want.HeadSHA)
			}
			if got.Need != tt.want.Need {
				t.Errorf("Need = %q; want %q", got.Need, tt.want.Need)
			}
			if !reflect.DeepEqual(got.Renames, tt.want.Renames) {
				t.Errorf("Renames = %+v; want %+v", got.Renames, tt.want.Renames)
			}
			if !reflect.DeepEqual(got.BatchGate, tt.want.BatchGate) {
				t.Errorf("BatchGate = %+v; want %+v", got.BatchGate, tt.want.BatchGate)
			}
			digest := distill(got)
			if !reflect.DeepEqual(digest.Renames, tt.want.Renames) {
				t.Errorf("distill(report).Renames = %+v; want %+v", digest.Renames, tt.want.Renames)
			}
			if !reflect.DeepEqual(digest.BatchGate, tt.want.BatchGate) {
				t.Errorf("distill(report).BatchGate = %+v; want %+v", digest.BatchGate, tt.want.BatchGate)
			}
			if !reflect.DeepEqual(digest.SignatureChanges, tt.want.SignatureChanges) {
				t.Errorf("distill(report).SignatureChanges = %+v; want %+v", digest.SignatureChanges, tt.want.SignatureChanges)
			}
		})
	}
}

func TestParseReport_Rejects(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// content is the file body; missing leaves the file absent instead.
		content string
		missing bool
	}{
		{name: "an unknown key", content: "status: OK\nhead_sha: abc123\nextra_field: surprise\n"},
		{name: "a retired deviations key", content: "status: OK\nhead_sha: abc123\ndeviations: []\n"},
		{name: "a missing head_sha", content: "status: OK\nhead_sha: \"\"\n"},
		{name: "an unrecognized status", content: "status: MAYBE\nhead_sha: abc123\n"},
		{name: "NEEDS_PARENT without a need", content: "status: NEEDS_PARENT\nhead_sha: abc123\nneed: \"  \"\n"},
		{name: "a need on an OK report", content: "status: OK\nhead_sha: abc123\nneed: change gate.yaml\n"},
		{name: "a rename with no new glyph", content: "status: OK\nhead_sha: abc123\nrenames:\n  - old: sub#Old\n    reason: collides\n"},
		{name: "a rename with an empty old glyph", content: "status: OK\nhead_sha: abc123\nrenames:\n  - old: \" \"\n    new: sub#New\n    reason: collides\n"},
		{name: "a rename to the same glyph", content: "status: OK\nhead_sha: abc123\nrenames:\n  - old: sub#Same\n    new: sub#Same\n    reason: collides\n"},
		{name: "a signature change with no target", content: "status: OK\nhead_sha: abc123\nsignature_changes:\n  - declared: func F()\n    built: func F() error\n    reason: x\n"},
		{name: "a signature change with no built signature", content: "status: OK\nhead_sha: abc123\nsignature_changes:\n  - target: sub#F\n    declared: func F()\n    reason: x\n"},
		{name: "an unrecognized batch gate result", content: "status: OK\nhead_sha: abc123\nbatch_gate:\n  result: amber\n"},
		{name: "unrelated failures on a passed batch gate", content: "status: OK\nhead_sha: abc123\nbatch_gate:\n  result: passed\n  unrelated:\n    - TestClone: a timeout\n"},
		{name: "an OK report over a failed batch gate naming no unrelated failure", content: "status: OK\nhead_sha: abc123\nbatch_gate:\n  result: failed\n"},
		{name: "an empty unrelated failure", content: "status: FAILED\nhead_sha: abc123\nbatch_gate:\n  result: failed\n  unrelated:\n    - \" \"\n"},
		{name: "malformed YAML", content: "status: [this is not a mapping\n"},
		{name: "an empty file", content: ""},
		{name: "a missing file", missing: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "report.yaml")
			if !tt.missing {
				if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
			}

			if _, err := ParseReport(path); err == nil {
				t.Fatalf("ParseReport() error = nil; want an error")
			}
		})
	}
}
