// testmain_test.go runs the package's tests under tmuxkit.Main,
// so every temp file and socket lives in the lymtemp run directory.
// A test binary started as the connecting-peer helper runs its body first and never reaches the tests.

package creelengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

func TestMain(m *testing.M) {
	runPeerHelperWhenAsked()
	os.Exit(tmuxkit.Main(m))
}
