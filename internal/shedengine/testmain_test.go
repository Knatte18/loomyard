// testmain_test.go runs the package's tests under testmain.Main,
// so their temp files live in the process run directory and go with it.
// It also makes git hermetic first, since some tests build hubs and run git.

package shedengine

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
