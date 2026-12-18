// testmain_test.go wires the package's test binary into the hermetic git test environment:
// gitkit.HermeticGitEnv() runs once before any test,
// so the package's git-spawning fixtures never inherit the operator's global gitconfig (see PATTERN-test-isolation).
// The binary also runs under tmux isolation through testmain.Main,
// and it never writes the operator's VS Code keybindings.json.

package ideengine

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs HermeticGitEnv before spawning git tests.
// It points KeybindingsPath at a temporary directory for the whole package run.
// It points LymBinary at a stand-in path in that directory, since the test binary is no lym.
// It then runs the tests under testmain.Main.
// KeybindingsPath is process-global state, so no test writes the operator's real keybindings.json.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	dir, err := lymtemp.MkdirTemp("keybindings-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create keybindings dir:", err)
		os.Exit(1)
	}
	KeybindingsPath = func() (string, error) { return filepath.Join(dir, "keybindings.json"), nil }
	LymBinary = func() (string, error) { return filepath.Join(dir, "lym"), nil }
	code := testmain.Main(m)
	os.RemoveAll(dir)
	os.Exit(code)
}
