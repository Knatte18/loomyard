// testmain_test.go gives the package's tests a hermetic git environment.
// It keeps reedcli's git-spawning fixtures from inheriting the operator's global gitconfig (see PATTERN-test-isolation).

package reedcli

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
