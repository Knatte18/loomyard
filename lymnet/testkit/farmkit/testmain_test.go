// testmain_test.go keeps the temp files of the package's tests in the process run directory,
// and they go with it.

package farmkit_test

import (
	"os"
	"testing"

	"github.com/Knatte18/lymnet/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
