// testmain_test.go gives the package's tests a hermetic git environment and tmux isolation (PATTERN-test-isolation).
// Do not remove it: the burler command spawns `git rev-parse` indirectly, past the Hermetic Git Test Environment guard.
// The package needs this git-config isolation and also a per-test state-root redirect (t.Setenv).

package burlercli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests with a hermetic git environment and tmux isolation.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
