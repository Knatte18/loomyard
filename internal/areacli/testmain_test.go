// testmain_test.go runs the package's tests under the hermetic git environment and tmuxkit.Main.
// A copy of the test binary run with the probe variable set acts as a probe instead.

package areacli_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// probeEnv names the variable that turns the test binary into a probe of what its process may reach.
const probeEnv = "AREACLI_PROBE"

func TestMain(m *testing.M) {
	if os.Getenv(probeEnv) != "" {
		os.Exit(runProbe(os.Args[1:]))
	}
	gitkit.HermeticGitEnv()
	os.Exit(tmuxkit.Main(m))
}
