// testmain_test.go runs the package's tests under tmux isolation.

package tiergate_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests under tmux isolation.
func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
