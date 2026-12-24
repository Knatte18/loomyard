// testmain_test.go holds the package's `TestMain`.
// The temp files of the package's tests live in the process run directory and go with it.

package reportconfig_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
