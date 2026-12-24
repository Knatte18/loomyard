// testmain_test.go wires cmd/lym's test binary into the hermetic git test environment.
// gitkit.HermeticGitEnv() runs once before any test, so the e2e tests never inherit the operator's global gitconfig.
// It mutates this process's own environment, which launched child processes inherit by default,
// so the no-daemon guarantee reaches through the launched binary.

package main

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/testkit/farmstart"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs HermeticGitEnv() before any test spawns git, then runs the tests under testmain.Main.
// A copy of the binary that a test started as a part of its sshd container serves that part instead.
func TestMain(m *testing.M) {
	farmstart.ServeRole(func([]string) (int, bool) { return 0, false })
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
