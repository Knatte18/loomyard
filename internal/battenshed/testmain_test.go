// testmain_test.go runs the package's tests under tmuxkit.Main.
// Their temp files live in the process run directory, so they go with it.
// A binary a test starts as a file size limit child runs its one operation instead of the tests.

package battenshed

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

func TestMain(m *testing.M) {
	if code, isChild := fsizekit.ServeChild(); isChild {
		os.Exit(code)
	}
	os.Exit(tmuxkit.Main(m))
}
