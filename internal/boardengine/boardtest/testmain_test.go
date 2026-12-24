// `testmain_test.go` holds the `TestMain` of the package's test binary.
// It keeps the git that the tests spawn from inheriting the operator's global gitconfig.

package boardtest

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
