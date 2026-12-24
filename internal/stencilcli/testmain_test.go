// testmain_test.go runs the package's tests under the hermetic git test environment,
// so no git-spawning fixture, the integration-tagged hub fixture and the direct board-history commits included,
// inherits the operator's global gitconfig (see PATTERN-test-isolation).

package stencilcli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain sets up the hermetic git test environment before any test spawns git, then runs the tests.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
