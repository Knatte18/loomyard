// atquestion_integration_test.go pins the production wiring that reads a task worktree's runs as idle at a question.

package pairteardown

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestNewReadsAnAgentRunAtAQuestion writes a running run whose turn ended without its output file, then the file.
func TestNewReadsAnAgentRunAtAQuestion(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := t.TempDir()
	taskRoot := filepath.Join(hub, "slug")
	runDir := filepath.Join(taskRoot, lymdirs.DotLymDirName, "shuttle", "run")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatalf("create the run directory: %v", err)
	}
	gitkit.MustRun(t, taskRoot, "git", "init")

	events := filepath.Join(runDir, "events.jsonl")
	output := filepath.Join(runDir, "report.md")
	record, err := json.Marshal(map[string]any{
		"strandGuid": "guid", "strandName": "hub:slug:writer", "outcome": "running",
		"eventsPath": events, "outputFiles": []string{output},
	})
	if err != nil {
		t.Fatalf("encode the run record: %v", err)
	}
	for path, data := range map[string][]byte{
		filepath.Join(runDir, "run.json"): record,
		events:                            []byte(`{"hook_event_name":"Stop"}` + "\n"),
	} {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	td, err := New(&lymcwd.Location{HubPath: hub, AnchorRel: "."})
	if err != nil {
		t.Fatalf("New() = %v; want nil", err)
	}
	if !td.atQuestion("slug") {
		t.Errorf("atQuestion() = false for a turn end with no output file; want true")
	}
	if err := os.WriteFile(output, []byte("done"), 0o644); err != nil {
		t.Fatalf("write the output file: %v", err)
	}
	if td.atQuestion("slug") {
		t.Errorf("atQuestion() = true once the output file exists; want false")
	}
}
