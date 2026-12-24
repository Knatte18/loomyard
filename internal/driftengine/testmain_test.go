// testmain_test.go sets the hermetic git environment, so tests that spawn git ignore the operator's gitconfig,
// and runs the package's tests through the shared test runner,
// which puts every temp file in the process run directory.

package driftengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
