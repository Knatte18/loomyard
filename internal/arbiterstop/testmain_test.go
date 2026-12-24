// testmain_test.go sets up the package's test run with a hermetic git setup,
// and with temp files that live in the process run directory and go with it.

package arbiterstop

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
