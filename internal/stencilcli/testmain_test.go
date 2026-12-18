// testmain_test.go wires the package's test binary into the hermetic git test environment:
// gitkit.HermeticGitEnv() runs once before any test in this package spawns git.
// stencilcli's git-spawning fixtures never inherit the operator's global gitconfig:
// the integration-tagged hub fixture and this package's own direct board-history commits (see PATTERN-test-isolation).

package stencilcli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs gitkit.HermeticGitEnv() before any test spawns git, then runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
