// audit_incremental_test.go covers the seen-set filtering of AuditForksIncremental.
// Only fork transcripts whose path is not a key of seenTranscripts are reported in Forks.
// The parent facts are unaffected by the seen set and always read in full.
// Fixture transcripts are written directly with os.WriteFile: no fixture files, no subprocess.

package claudeengine

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAuditForksIncremental_SeenSetFiltering proves that Forks reports only the fork transcripts not yet seen.
// The parent facts are read in full.
func TestAuditForksIncremental_SeenSetFiltering(t *testing.T) {
	tiergate.Require(t, 0)
	home := t.TempDir()
	t.Setenv("HOME", home)

	workdir := "/home/op/incremental"
	sessionID := "sess-incremental"
	projectDir := filepath.Join(home, ".claude", "projects", encodeForTest(workdir))

	writeParentTranscript(t, projectDir, sessionID, []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Agent","input":{"subagent_type":"fork"}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Write","input":{"file_path":"/repo/z.go","content":"z"}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{"command":"go build ./..."}}]}}`,
	})
	subagentsDir := filepath.Join(projectDir, sessionID, "subagents")
	fork1 := writeForkTranscript(t, subagentsDir, "01-fork.jsonl", []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Read","input":{"file_path":"/repo/x.go"}}]}}`,
	})
	fork2 := writeForkTranscript(t, subagentsDir, "02-fork.jsonl", []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Read","input":{"file_path":"/repo/y.go"}}]}}`,
	})

	audit, err := New().AuditForksIncremental(sessionID, workdir, map[string]bool{fork1: true})
	if err != nil {
		t.Fatalf("AuditForksIncremental() error: %v", err)
	}

	if len(audit.Forks) != 1 {
		t.Fatalf("len(Forks) = %d; want 1 (fork1 already seen)", len(audit.Forks))
	}
	if audit.Forks[0].TranscriptPath != fork2 {
		t.Errorf("Forks[0].TranscriptPath = %q; want %q (the unseen fork)", audit.Forks[0].TranscriptPath, fork2)
	}
	if audit.SpawnCalls != 1 {
		t.Errorf("SpawnCalls = %d; want 1", audit.SpawnCalls)
	}
	if audit.ParentWriteCalls != 1 || !slices.Equal(audit.ParentWrites, []string{"/repo/z.go"}) {
		t.Errorf("ParentWriteCalls/ParentWrites = %d/%v; want 1/[\"/repo/z.go\"]", audit.ParentWriteCalls, audit.ParentWrites)
	}
	if !slices.Equal(audit.ParentBashCommands, []string{"go build ./..."}) {
		t.Errorf("ParentBashCommands = %v; want [\"go build ./...\"]", audit.ParentBashCommands)
	}
}
