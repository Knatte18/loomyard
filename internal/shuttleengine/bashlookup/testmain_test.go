// testmain_test.go gives the package's test binary an isolated tmux socket directory through testmain.Main.

package bashlookup_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
