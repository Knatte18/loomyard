// testmain_test.go puts cmd/lym's test binary in the hermetic git test environment,
// so the e2e tests never inherit the operator's global gitconfig.
// Launched binaries inherit that environment by default, so the no-daemon guarantee reaches through them.

package main

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/testkit/farmstart"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the tests in the hermetic git environment, which is in place before any test spawns git.
// A copy of the binary that a test started as a part of its sshd container serves that part instead.
func TestMain(m *testing.M) {
	farmstart.ServeRole(func([]string) (int, bool) { return 0, false })
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
