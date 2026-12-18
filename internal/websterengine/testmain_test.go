// testmain_test.go wires the package's test binary into the hermetic git test environment:
// gitkit.HermeticGitEnv() runs once before any test,
// so the package's git-spawning fixtures never inherit the operator's global gitconfig (see PATTERN-test-isolation).
// They include begin-batch's HeadSHA capture, record-batch's ChangedFiles/Dirty, and chain rollback's ResetHard.
// Every tier0 test in this package spawns nothing; only the tier1 tests reach git.
// TestMain still runs for the whole test binary, whichever tier a run selects.

package websterengine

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
