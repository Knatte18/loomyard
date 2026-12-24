// testmain_test.go sets up the package's test run.
// The tests' temp files live in the process run directory and go with it.

package agentconfig_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
