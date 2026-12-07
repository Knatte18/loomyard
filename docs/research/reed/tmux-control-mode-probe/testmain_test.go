// testmain_test.go runs the study's tests under tmuxkit.Main, so their tmux servers live in a private socket directory.

package tmuxcontrolprobe

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestMain runs the tests under tmuxkit.Main, which isolates every tmux server they start and sweeps it at the end.
func TestMain(m *testing.M) {
	os.Exit(tmuxkit.Main(m))
}
