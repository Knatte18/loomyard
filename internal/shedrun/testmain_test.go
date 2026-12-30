// testmain_test.go sets up the package's tests so that their temp files live in the process run directory
// and go with it.
// A binary a test starts as a file size limit child runs its one operation instead of the tests.

package shedrun

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	if code, isChild := fsizekit.ServeChild(); isChild {
		os.Exit(code)
	}
	os.Exit(testmain.Main(m))
}
