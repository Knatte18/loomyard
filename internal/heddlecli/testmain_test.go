// testmain_test.go runs the package's tests under the hermetic git environment,
// so the hub-backed tests never reach the operator's gitconfig,
// and keeps every temp file in the process run directory.

package heddlecli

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
