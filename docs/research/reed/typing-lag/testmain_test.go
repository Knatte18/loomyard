// testmain_test.go runs the test binary as the study's pane program when its environment asks for that role.
// Otherwise it runs the tests under the hermetic git environment and testmain.Main.

package typinglag

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the pane program typistEnv names when it is set, and the tests otherwise.
// The tests copy a hub, which runs git, so they run under the hermetic git environment.
// They run under testmain.Main, which isolates every tmux server they start and sweeps it at the end.
func TestMain(m *testing.M) {
	switch os.Getenv(typistEnv) {
	case typistRole:
		os.Exit(runTypist())
	case busyRole:
		os.Exit(runBusy())
	}
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
