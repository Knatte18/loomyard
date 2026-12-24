// testmain_test.go wires the package's test binary into the hermetic git test environment and tmux isolation
// (see PATTERN-test-isolation).

package main

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests with tmux isolation, in a git environment made hermetic before any test spawns git.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
