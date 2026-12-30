// audit_parentfacts_test.go covers how AuditForks fills the parent-session facts of ForkAudit:
// the spawn counts, the write and bash facts, and the empty fork list of a session with no subagents directory.

package claudeengine

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAuditForks_ParentWritesAndBashInOrder(t *testing.T) {
	tiergate.Require(t, 0)
	home := t.TempDir()
	t.Setenv("HOME", home)

	workdir := "/home/op/parent-facts"
	sessionID := "sess-parent-facts"
	projectDir := filepath.Join(home, ".claude", "projects", encodeForTest(workdir))

	writeParentTranscript(t, projectDir, sessionID, []string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Agent","input":{"subagent_type":"general-purpose","name":"writer"}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Agent","input":{"subagent_type":"fork","name":"lens"}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Agent","input":{"subagent_type":"fork"}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Agent","input":{"name":"untyped"}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Write","input":{"file_path":"/repo/a.go","content":"x"}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Write","input":{"content":"no path key here"}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./..."}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Edit","input":{"file_path":"/repo/b.go","old_string":"a","new_string":"b"}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"NotebookEdit","input":{"notebook_path":"/repo/nb.ipynb","new_source":"1+1"}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"b2","name":"Bash","input":{"command":"git status"}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"b2","is_error":true,"content":"PreToolUse:Bash hook error: refused"}]}}`,
	})

	audit, err := New().AuditForks([]string{sessionID}, workdir)
	if err != nil {
		t.Fatalf("AuditForks() error: %v", err)
	}

	if audit.Forks == nil || len(audit.Forks) != 0 {
		t.Errorf("Forks = %#v; want an empty, non-nil slice", audit.Forks)
	}
	if audit.SpawnCalls != 4 || audit.NamedForkSpawns != 1 {
		t.Errorf("SpawnCalls/NamedForkSpawns = %d/%d; want 4/1", audit.SpawnCalls, audit.NamedForkSpawns)
	}
	if audit.ParentWriteCalls != 4 {
		t.Errorf("ParentWriteCalls = %d; want 4 (two Writes, Edit, NotebookEdit)", audit.ParentWriteCalls)
	}
	if want := []string{"/repo/a.go", "/repo/b.go", "/repo/nb.ipynb"}; !slices.Equal(audit.ParentWrites, want) {
		t.Errorf("ParentWrites = %v; want %v", audit.ParentWrites, want)
	}
	if want := []string{"go test ./...", "git status"}; !slices.Equal(audit.ParentBashCommands, want) {
		t.Errorf("ParentBashCommands = %v; want %v", audit.ParentBashCommands, want)
	}
	if want := []int{1}; !slices.Equal(audit.ParentRefusedBashCalls, want) {
		t.Errorf("ParentRefusedBashCalls = %v; want %v", audit.ParentRefusedBashCalls, want)
	}
}
