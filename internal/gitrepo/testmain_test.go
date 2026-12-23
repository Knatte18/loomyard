// testmain_test.go wires the package's test binary into the hermetic git test environment.
// gitkit.HermeticGitEnv() keeps gitrepo's git-spawning fixtures from inheriting the operator's global gitconfig.
// The binary also runs under tmux isolation through testmain.Main.
// The file carries no build tag, so its one TestMain compiles under every tag set;
// HermeticGitEnv() only sets environment and is exempt from Test Tier Purity.

package gitrepo_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs gitkit.HermeticGitEnv() before any test in this package spawns git.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
