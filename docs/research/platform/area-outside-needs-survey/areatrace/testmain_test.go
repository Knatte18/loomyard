// testmain_test.go runs the package's tests under tmuxkit.Main, which keeps any tmux server they start isolated.

package areatrace_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestMain runs the tests under tmuxkit.Main, which isolates every tmux server they start and sweeps it at the end.
func TestMain(m *testing.M) {
	os.Exit(tmuxkit.Main(m))
}
