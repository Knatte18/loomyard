// testmain_test.go runs the test binary under tmux isolation through testmain.Main.
// It serves every tier's tests, since the package's one test binary holds them all.

package statuspane

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
