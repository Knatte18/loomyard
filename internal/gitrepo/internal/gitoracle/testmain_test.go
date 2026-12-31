// testmain_test.go wires the package's test binary into the hermetic git environment.
// Spawned git never inherits the operator's global gitconfig.

package gitoracle

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests in the hermetic git environment.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
