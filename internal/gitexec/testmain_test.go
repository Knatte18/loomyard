// testmain_test.go wires the package's test binary into the hermetic git test environment.
// gitkit.HermeticGitEnv() runs once before any test.
// It keeps gitexec's git-spawning fixtures from inheriting the operator's global gitconfig.
// The binary also runs under tmux isolation through testmain.Main.
// This file is in the external package gitexec_test.

package gitexec_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs gitkit.HermeticGitEnv() before any test spawns git, then runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
