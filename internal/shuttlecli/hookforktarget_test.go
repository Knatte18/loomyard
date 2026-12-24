// hookforktarget_test.go checks which spawns the hidden hook-fork-target verb marks the target for,
// and the exit code 0 it keeps on a failure.

package shuttlecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHookForkTargetVerbMarksTheTargetOnlyForAFork(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	root := t.TempDir()
	runDir, target := filepath.Join(root, "run"), filepath.Join(root, "target")
	if err := os.Mkdir(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitkit.Git(t, root, "init", target)
	gitkit.Git(t, target, "commit", "--allow-empty", "-m", "first")
	run := func(engine, input string) string {
		t.Helper()
		cmd := Command()
		cmd.SetIn(strings.NewReader(input))
		var out bytes.Buffer
		if code := clihelp.ExecuteIn(cmd, root, &out, []string{shuttleengine.ForkTargetHookVerb, engine, runDir, target}); code != 0 {
			t.Errorf("hook-fork-target %s on %s = exit %d; want 0", engine, input, code)
		}
		return out.String()
	}
	const fork = `{"tool_name":"Agent","tool_input":{"subagent_type":"fork","prompt":"p"}}`

	for _, input := range []string{
		`{"tool_name":"Agent","tool_input":{"subagent_type":"general-purpose","prompt":"p"}}`,
		`{"tool_name":"Bash","tool_input":{"command":"ls"}}`,
		`{"agent_id":"agent-1","tool_name":"Agent","tool_input":{"subagent_type":"fork","prompt":"p"}}`,
	} {
		if out := run("claude", input); out != "" {
			t.Errorf("hook-fork-target on %s printed %q; want nothing", input, out)
		}
	}
	for _, failing := range [][2]string{{"claude", "{not json"}, {"no-such-engine", fork}} {
		if out := run(failing[0], failing[1]); !strings.HasPrefix(out, "shuttle: ") {
			t.Errorf("hook-fork-target %s on %s printed %q; want the verb's own report", failing[0], failing[1], out)
		}
	}
	if entries, err := os.ReadDir(runDir); err != nil || len(entries) != 0 {
		t.Fatalf("run directory before a fork = %v, %v; want it empty", entries, err)
	}

	if out := run("claude", fork); out != "" {
		t.Errorf("hook-fork-target on a fork printed %q; want nothing", out)
	}
	if entries, err := os.ReadDir(runDir); err != nil || len(entries) == 0 {
		t.Errorf("run directory after a fork = %v, %v; want the target's mark", entries, err)
	}
}
