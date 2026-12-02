// reinterpret_test.go covers RenameBoardPolicySkill over a hub's base reed.yaml and its worktrees' own files.

package reedengine_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRenameBoardPolicySkill pins that the base file is renamed.
// It also pins that a worktree's own file naming the retired skill is flagged.
// A worktree file already naming the new skill, or absent, is not flagged.
func TestRenameBoardPolicySkill(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		base        string
		worktree    string
		hasWorktree bool
		wantBase    string
		wantFlagged bool
	}{
		{name: "RetiredNameInBase", base: "run: ly:board-policy\n", wantBase: "run: board-policy\n"},
		{name: "RetiredNameInWorktreeFile", hasWorktree: true, worktree: "run: ly:board-policy\n", wantFlagged: true},
		{name: "NewNameInWorktreeFile", hasWorktree: true, worktree: "run: board-policy\n"},
		{name: "NoWorktreeFile"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			if tt.hasWorktree {
				if err := os.MkdirAll(configengine.ConfigDir(anchor), 0o755); err != nil {
					t.Fatalf("mkdir config dir: %v", err)
				}
				if err := os.WriteFile(configengine.ConfigFile(anchor, "reed"), []byte(tt.worktree), 0o644); err != nil {
					t.Fatalf("write worktree reed.yaml: %v", err)
				}
			}
			var base []byte
			if tt.base != "" {
				base = []byte(tt.base)
			}
			rewritten, _, flagged, err := reedengine.RenameBoardPolicySkill(base, []configengine.HubWorktree{{Name: "w", Anchor: anchor}})
			if err != nil {
				t.Fatalf("RenameBoardPolicySkill: %v", err)
			}
			if string(rewritten) != tt.wantBase {
				t.Errorf("RenameBoardPolicySkill base = %q; want %q", rewritten, tt.wantBase)
			}
			if tt.wantFlagged && (len(flagged) != 1 || !strings.Contains(flagged[0], configengine.ConfigFile(anchor, "reed"))) {
				t.Errorf("RenameBoardPolicySkill flagged = %v; want one line naming the worktree's reed.yaml", flagged)
			}
			if !tt.wantFlagged && len(flagged) != 0 {
				t.Errorf("RenameBoardPolicySkill flagged = %v; want none", flagged)
			}
		})
	}
}
