// testmain_test.go sets up the planglyph test binary: the hermetic git environment and the untagged types loader.

package planglyph

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// defaultTypesLoader is the types loader this package's tests run the plan gates with.
// It is nil, so no type load runs, an untagged test never spawns go list,
// and every plan gate answers caller-uncovered from its scan.
var defaultTypesLoader typesLoader

// TestMain sets up the hermetic git environment, then runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
