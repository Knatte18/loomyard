// testmain_test.go keeps the tmux servers and temp files of the package's tests in the run directory.

package tmuxrec_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
