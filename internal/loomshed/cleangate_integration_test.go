// cleangate_integration_test.go exercises NewCleanGate against a real scratch repository, at the integration tier.

package loomshed

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCleanGate(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name  string
		dirty func(t *testing.T, worktree string)
		// undo builds the gate that asks for changes to be put back in place of the one that asks for a commit.
		undo         bool
		wantPassed   bool
		wantFindings []string
		// wantAbsent is a substring the findings must not hold.
		wantAbsent string
	}{
		{
			name:       "a clean tree passes",
			dirty:      func(t *testing.T, worktree string) {},
			wantPassed: true,
		},
		{
			name: "an ignored file passes",
			dirty: func(t *testing.T, worktree string) {
				filekit.Write(t, filepath.Join(worktree, ".scratch", "notes.md"), "scratch\n")
			},
			wantPassed: true,
		},
		{
			name: "untracked files fail naming each, one named by a blank included",
			dirty: func(t *testing.T, worktree string) {
				filekit.Write(t, filepath.Join(worktree, "200k"), "cautious base est\n")
				filekit.Write(t, filepath.Join(worktree, " "), "trial\n")
			},
			wantFindings: []string{"200k", `" "`, "Commit each one that belongs to the change, delete the rest", "lym loom set-aside"},
		},
		{
			name:         "a modified tracked file fails naming it",
			dirty:        func(t *testing.T, worktree string) { filekit.Write(t, filepath.Join(worktree, "a.txt"), "changed\n") },
			wantFindings: []string{"a.txt"},
		},
		{
			name:         "the undo gate asks for a modified file to be put back, never committed",
			dirty:        func(t *testing.T, worktree string) { filekit.Write(t, filepath.Join(worktree, "a.txt"), "changed\n") },
			undo:         true,
			wantFindings: []string{"a.txt", "Never commit", "put each changed file back", "lym loom undo"},
			wantAbsent:   "Commit each one",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worktree := newScratchRepo(t)
			gitkit.CommitFile(t, worktree, ".gitignore", ".scratch/\n", "ignore scratch")
			tt.dirty(t, worktree)

			gate := NewCleanGate(worktree)
			if tt.undo {
				gate = NewUndoCleanGate(worktree)
			}
			got, err := gate()
			if err != nil {
				t.Fatalf("gate() error = %v; want nil", err)
			}
			if got.Passed != tt.wantPassed {
				t.Errorf("gate() Passed = %v; want %v (findings %q)", got.Passed, tt.wantPassed, got.Findings)
			}
			for _, want := range tt.wantFindings {
				if !strings.Contains(got.Findings, want) {
					t.Errorf("gate() Findings = %q; want it to contain %q", got.Findings, want)
				}
			}
			if tt.wantAbsent != "" && strings.Contains(got.Findings, tt.wantAbsent) {
				t.Errorf("gate() Findings = %q; want no %q", got.Findings, tt.wantAbsent)
			}
		})
	}
}
