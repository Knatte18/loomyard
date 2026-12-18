// testmain_test.go runs the package's tests under the hermetic git environment and testmain.Main,
// so their temp files live in the process run directory and go with it.

package weaverengine_test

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
