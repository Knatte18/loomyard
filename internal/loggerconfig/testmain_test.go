// testmain_test.go holds the TestMain of the package's tests.
// Their temp files live in the process run directory and go with it.

package loggerconfig_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
