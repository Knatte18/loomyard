// testmain_test.go runs the package's tests under tmuxkit.Main,
// so their temp files live in the process run directory and go with it.
// It carries no build tag, so it compiles into every tag set.

package tenternetdoc_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

func TestMain(m *testing.M) {
	os.Exit(tmuxkit.Main(m))
}
