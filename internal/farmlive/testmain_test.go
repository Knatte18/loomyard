// testmain_test.go runs the test binary under hermetic git and tmux isolation.

package farmlive_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/lymnet/farmserve"
)

// TestMain runs the tests under tmux isolation, with git cut off from the operator's configuration.
// It also hands the farm the facts of the shipped languages, since some tests run the server in this process.
func TestMain(m *testing.M) {
	farmserve.UseLanguages(gateslot.FarmFacts(langtable.Shipped()))
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
