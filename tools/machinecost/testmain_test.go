// testmain_test.go runs the package's tests under hermetic git and tmux isolation.
// PATTERN-test-isolation sets both.

package main

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests under hermetic git and tmux isolation,
// with git isolated before any test spawns it.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
