// testmain_test.go runs the package's tests under the hermetic git environment and testmain.Main.
// The hub-backed integration tests never reach the operator's gitconfig,
// and every temp file lives in the process run directory.

package driftcli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain sets FABRIC_SKIP_PUSH before any test runs,
// so a lym command a test runs commits to its hub's Bolt checkout without starting a detached pusher,
// which would outlive the test's hub.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Setenv("FABRIC_SKIP_PUSH", "1")
	os.Exit(testmain.Main(m))
}
