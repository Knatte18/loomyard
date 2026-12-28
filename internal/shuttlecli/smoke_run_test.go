// smoke_run_test.go holds the live round-trip test for `lym shuttle run`, TestSmokeShuttleRunWritesOutputAndCleans.
// It also holds what the smoke files share, such as reedStatusStrand.
// The test skips unless tier 3 is selected and a claude binary resolves.

package shuttlecli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/testkit/llmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// smokeClaudeModel is the model every real `claude` process this package spawns must run on.
// Every test checks something mechanical: a file's content, an envelope field, or whether a strand is still tracked.
// A stronger model buys none of that.
// Leaving the model unpinned only spends the account default's tokens on each real spawn.
// A test that needs model-specific behaviour must say so explicitly rather than silently omit the pin.
const smokeClaudeModel = "haiku"

// reedStatusStrand runs `lym reed status` in the current worktree and returns the tracked strand record for guid.
// The second result is false when status does not list guid.
func reedStatusStrand(t *testing.T, guid string) (map[string]any, bool) {
	t.Helper()
	var out bytes.Buffer
	if code := clihelp.Execute(reedcli.Command(), &out, []string{"status"}); code != 0 {
		t.Fatalf("reed status = %d; want 0, output: %s", code, out.String())
	}
	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse status result: %v; output: %s", err, out.String())
	}
	strands, _ := result["strands"].([]any)
	for _, s := range strands {
		strand, _ := s.(map[string]any)
		if strand["guid"] == guid {
			return strand, true
		}
	}
	return nil, false
}

func TestSmokeShuttleRunWritesOutputAndCleans(t *testing.T) {
	tiergate.Require(t, 3)
	llmkit.Claude(t, "LYM_REED_CLAUDE")

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	tmuxkit.ReleaseOnCleanup(t, h.Path)
	registerReedServer(t, h)
	t.Chdir(h.PrimeWorktree())
	t.Cleanup(func() {
		var buf bytes.Buffer
		clihelp.Execute(reedcli.Command(), &buf, []string{"down"})
	})

	// The session must be up before a pane can be bound to a strand in it.
	var reedOut bytes.Buffer
	if code := clihelp.Execute(reedcli.Command(), &reedOut, []string{"up"}); code != 0 {
		t.Fatalf("reed up = %d; want 0, output: %s", code, reedOut.String())
	}

	outputPath := filepath.Join(h.PrimeWorktree(), "smoke-run-output.txt")
	prompt := fmt.Sprintf("write exactly DONE to %s then stop", outputPath)

	var out bytes.Buffer
	code := clihelp.Execute(Command(), &out, []string{
		"run",
		"--prompt", prompt,
		"--output-file", outputPath,
		"--model", smokeClaudeModel,
		"--timeout", "5m",
	})
	if code != 0 {
		t.Fatalf("shuttle run = %d; want 0, output: %s", code, out.String())
	}

	var result map[string]any
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("parse run result: %v; output: %s", err, out.String())
	}
	if outcome, _ := result["outcome"].(string); outcome != "done" {
		t.Fatalf("run outcome = %q; want \"done\"; output: %s", outcome, out.String())
	}

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read output file: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "DONE" {
		t.Errorf("output file content = %q; want \"DONE\"", got)
	}

	guid, _ := result["guid"].(string)
	if guid == "" {
		t.Fatalf("run result missing guid: %v", result)
	}
	if strand, found := reedStatusStrand(t, guid); found {
		t.Errorf("reed status still lists strand %s after a \"done\" outcome; want it removed; strand: %v", guid, strand)
	}

	runDir, _ := result["runDir"].(string)
	if runDir == "" {
		t.Fatalf("run result missing runDir: %v", result)
	}
	if _, err := os.Stat(runDir); !os.IsNotExist(err) {
		t.Errorf("run dir %s still exists after a \"done\" outcome (stat err=%v); want it removed", runDir, err)
	}
}
