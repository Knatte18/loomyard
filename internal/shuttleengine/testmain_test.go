// testmain_test.go runs the package's tests under testmain.Main in the hermetic git test environment;
// their temp files live in the process run directory and go with it.

package shuttleengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
