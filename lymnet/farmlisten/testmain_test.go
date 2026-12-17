// testmain_test.go runs the test binary isolated from the operator's files and processes.
// A test binary started as the tent peer runs its body first and never reaches the tests.

package farmlisten_test

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/testkit/testmain"
)

// TestMain runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	runTentPeerWhenAsked()
	os.Exit(testmain.Main(m))
}
