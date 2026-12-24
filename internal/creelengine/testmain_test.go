// `testmain_test.go` runs the package's tests through the shared test runner,
// so every temp file and socket lives in the lymtemp run directory.
// A test binary started as the connecting-peer helper never reaches the tests.

package creelengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	runPeerHelperWhenAsked()
	os.Exit(testmain.Main(m))
}
