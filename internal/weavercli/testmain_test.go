// testmain_test.go sets up the package's test run:
// temp files live in the process run directory and go with it,
// and the git environment is made hermetic before any test, since the wiring tests spawn git through hub fixtures.

package weavercli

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
