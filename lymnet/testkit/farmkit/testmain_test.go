// testmain_test.go runs the package's tests under testmain.Main.
// Their temp files then live in the process run directory and go with it.

package farmkit_test

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
