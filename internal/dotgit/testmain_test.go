// testmain_test.go sets up the package's test run, with a hermetic git environment for the tests that spawn git.
// It must not move into package dotgit: its imports reach dotgit, so the move would make an import cycle.

package dotgit_test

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
