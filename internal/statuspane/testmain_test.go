// testmain_test.go runs the test binary under tmux isolation.
// It serves every tier's tests, since the package's one test binary holds them all.

package statuspane

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
