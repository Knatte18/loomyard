// testmain_test.go sets up the planglyph test binary: the hermetic git environment and the untagged types loader.

package planglyph

import (
	"errors"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"golang.org/x/tools/go/packages"
)

// failingTypesLoader is the types loader of the untagged tier:
// it fails without spawning, so every plan gate answers caller-uncovered from its scan.
type failingTypesLoader struct{}

func (failingTypesLoader) load(string, []string) ([]*packages.Package, error) {
	return nil, errors.New("type load disabled in the untagged tier")
}

// defaultTypesLoader is the types loader this package's tests run the plan gates with,
// so an untagged test never spawns go list.
var defaultTypesLoader typesLoader = failingTypesLoader{}

// TestMain sets up the hermetic git environment, then runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
