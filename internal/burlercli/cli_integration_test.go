// cli_integration_test.go checks end to end, with real standalone state and stencil seed, that outside any git
// repository the standalone pre-run reaches a verb's own RunE rather than failing with a cwd-resolution error.
// The hermetic git environment for `git rev-parse` comes from testmain_test.go.

package burlercli

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCommand_StandalonePreRun_ReachesRunsOwnValidationGateAndLeavesTargetUntouched(t *testing.T) {
	tiergate.Require(t, 1)
	target := t.TempDir()
	// Not parallel: t.Setenv panics under a parallel test.
	// The redirect keeps the standalone state directory out of the operator's home directory.
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())

	var out strings.Builder
	exitCode := clihelp.ExecuteIn(Command(), target, &out, []string{"run"})

	if exitCode != 1 {
		t.Fatalf(`ExecuteIn(%q, [run]) = %d; want 1, output: %s`, target, exitCode, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "burler: --profile is required") {
		t.Errorf(`ExecuteIn(%q, [run]) output missing the run verb's own flag-validation error; got: %q`, target, got)
	}
	if strings.Contains(got, "not a git repository") {
		t.Errorf(`ExecuteIn(%q, [run]) output looks like a cwd-resolution failure, not the run verb's own validation gate; got: %q`, target, got)
	}

	after, err := os.ReadDir(target)
	if err != nil {
		t.Fatalf("ReadDir(%q) after = %v", target, err)
	}
	if len(after) != 0 {
		names := make([]string, len(after))
		for i, e := range after {
			names[i] = e.Name()
		}
		t.Errorf("target directory %q gained entries from a standalone invocation: %v; want it byte-for-byte unchanged -- no hidden state tree, no lock file, no rendered prompt", target, names)
	}
}
