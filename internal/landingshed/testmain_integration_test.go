// testmain_integration_test.go wires this package's integration test binary into the hermetic git test environment.
// The package's integration tests spawn git, some of them through hubforge fixtures.
// They follow the Test Tier Purity Invariant and the Hermetic Git Test Environment Invariant.

package landingshed_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests in a hermetic git environment.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
