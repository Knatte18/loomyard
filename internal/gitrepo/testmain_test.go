// testmain_test.go gives the package's test binary a hermetic git environment and tmux isolation.
// The file carries no build tag, so its one TestMain compiles under every tag set;
// the git setup only sets environment and is exempt from Test Tier Purity.

package gitrepo_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain sets up the hermetic git environment before any test in this package spawns git,
// so no git-spawning fixture inherits the operator's global gitconfig.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
