// testmain_test.go wires the package's test binary into the hermetic git test environment.
// Its git-spawning fixtures do not inherit the operator's global gitconfig.
// See PATTERN-test-isolation.
// The binary also runs under tmux isolation through testmain.Main.

package boardcli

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
