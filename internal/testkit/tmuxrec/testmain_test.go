// testmain_test.go runs the package's tests under testmain.Main.
// Their tmux servers and temp files then live in the run directory.

package tmuxrec_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
