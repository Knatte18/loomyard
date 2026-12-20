// cli_test.go covers quarrycli's cobra seam: Command()'s exact child set and the probe.
// Per-query answer coverage lives in verbs_test.go.

package quarrycli

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestProbe asserts that the probe passes from a directory outside any repository and answers with the commit.
func TestProbe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	var out bytes.Buffer
	if code := clihelp.ExecuteIn(Command(), t.TempDir(), &out, []string{"probe"}); code != 0 {
		t.Fatalf("lym quarry probe exit = %d; want 0; output: %s", code, out.String())
	}
	var envelope map[string]any
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("lym quarry probe output %q is no JSON envelope: %v", out.String(), err)
	}
	if _, ok := envelope["commit"]; !ok {
		t.Errorf("lym quarry probe envelope = %v; want a commit key", envelope)
	}
}

// TestCommand_ExactChildSet asserts Command()'s child set is exactly toc, glyphs, resolve, expand, move and probe.
func TestCommand_ExactChildSet(t *testing.T) {
	tiergate.Require(t, 0)
	cmd := Command()

	want := map[string]bool{"toc": true, "glyphs": true, "resolve": true, "expand": true, "move": true, "probe": true}
	got := map[string]bool{}
	for _, child := range cmd.Commands() {
		got[child.Name()] = true
	}

	for name := range want {
		if !got[name] {
			t.Errorf("Command() is missing child %q", name)
		}
	}
	for name := range got {
		if !want[name] {
			t.Errorf("Command() has unexpected child %q", name)
		}
	}
}
