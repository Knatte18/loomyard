// testmain_test.go runs the package's tests under a hermetic git environment,
// so the hub-backed tests never reach the operator's gitconfig and every temp file lives in the process run directory.

package slackengine_test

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
