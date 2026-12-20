// report_test.go covers ParseReport's strict-decode rejections.
// Those cover an unknown key, a missing head_sha, an unrecognized status, and a need missing or misplaced.
// They also cover a malformed rename, a malformed batch gate, malformed YAML, an empty file and a missing file.

package websterengine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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
