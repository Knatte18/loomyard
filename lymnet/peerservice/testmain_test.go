// testmain_test.go runs the package's tests cut off from the operator's temp, state, config and git files.

package peerservice_test

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
