// testmain_test.go wires the package's test binary into the hermetic git environment (see PATTERN-test-isolation).
// gitkit.HermeticGitEnv() runs before any test, so spawned git never inherits the operator's global gitconfig.
// testmain.Main then runs the tests and removes the run directory that HermeticGitEnv writes its neutral config into.

package gitoracle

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
