// testmain_integration_test.go gives this package's integration test binary a hermetic git environment,
// since its tests build a real hub and so spawn git
// (Test Tier Purity Invariant, Hermetic Git Test Environment Invariant).

package shedcli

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
