// testmain_test.go keeps the package's git-spawning test fixtures off the operator's global gitconfig
// (see PATTERN-test-isolation).
// Keep it in the external package lymcwd_test: gitkit imports lymcwd (the gitkit Leaf Invariant's direction),
// so an internal test file importing gitkit would close a test-build cycle.

package lymcwd_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests in the hermetic git test environment.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
