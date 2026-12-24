// testmain_test.go gives the package's test binary a hermetic git environment and tmux isolation.
// Its git-spawning fixtures never inherit the operator's global gitconfig (see PATTERN-test-isolation),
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

// TestMain runs the tests with a hermetic git environment and under tmux isolation.
// For the whole package run, KeybindingsPath names a file in a temporary directory,
// and LymBinary a stand-in path in that directory, since the test binary is no lym.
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
