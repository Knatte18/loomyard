// testmain_test.go runs the package's tests under testmain.Main and the hermetic git environment,
// so their temp files live in the process run directory and go with it,
// and their git reads none of the operator's config.
// It carries no build tag, so it compiles into every tag set.

package tenting_test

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
