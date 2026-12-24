// testmain_test.go runs the test binary isolated from the operator's files and processes.

package farmcaller_test

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/testkit/testmain"
)

// TestMain runs the tests isolated from the operator's files and processes.
func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
