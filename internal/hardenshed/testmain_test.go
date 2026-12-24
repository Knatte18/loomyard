// testmain_test.go is the entry point of the package's tests.
// Their temp files live in the process run directory and go with it.

package hardenshed

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
