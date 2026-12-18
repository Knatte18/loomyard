// testmain_test.go wires the package's test binary into the hermetic git test environment:
// gitkit.HermeticGitEnv() runs once before any test, so lymcwd's git-spawning fixtures never
// inherit the operator's global gitconfig (see
// PATTERN-test-isolation).
// This file lives in the external package lymcwd_test, not the internal lymcwd package: gitkit
// imports lymcwd (the gitkit Leaf Invariant's direction), so an internal test file importing
// gitkit would close a test-build cycle.

package lymcwd_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs gitkit.HermeticGitEnv() before any test in this package spawns git.
// It then runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
