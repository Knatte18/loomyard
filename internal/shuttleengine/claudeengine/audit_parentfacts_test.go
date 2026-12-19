// audit_parentfacts_test.go covers how AuditForks fills the parent-session facts of ForkAudit:
// the spawn counts, the write and bash facts, and the empty fork list of a session with no subagents directory.
// The test writes its transcript itself, so it reads no fixture file and runs no subprocess.

package claudeengine

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAuditForks_ParentWritesAndBashInOrder checks the parent's own tool calls, in transcript order:
// Write, Edit and NotebookEdit fill ParentWriteCalls and ParentWrites, and Bash fills ParentBashCommands.
// A write with no path key counts as a call and adds no entry.
// NamedSpawns counts every named Agent call, and NamedForkSpawns only the named calls of the fork type.
// A session with no subagents directory reports an empty, non-nil fork list and still reports these facts.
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
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{"command":"git status"}}]}}`,
	})

	audit, err := New().AuditForks(sessionID, workdir)
	if err != nil {
		t.Fatalf("AuditForks() error: %v", err)
	}

	if audit.Forks == nil || len(audit.Forks) != 0 {
		t.Errorf("Forks = %#v; want an empty, non-nil slice", audit.Forks)
	}
	if audit.SpawnCalls != 4 || audit.NamedSpawns != 3 || audit.NamedForkSpawns != 1 {
		t.Errorf("SpawnCalls/NamedSpawns/NamedForkSpawns = %d/%d/%d; want 4/3/1",
			audit.SpawnCalls, audit.NamedSpawns, audit.NamedForkSpawns)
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
}
