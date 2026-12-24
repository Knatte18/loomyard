// testmain_test.go sets up this package's test binary to run in a hermetic git environment.
// The environment keeps git fixtures from inheriting the operator's global gitconfig.
// The binary also runs under tmux isolation through `testmain.Main`.
// See PATTERN-test-isolation.

package boardengine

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
