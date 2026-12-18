// testmain_test.go runs the package's tests under testmain.Main.
// Their temp files then live in the process run directory and go with it.

package permkit_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
