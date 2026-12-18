// testmain_test.go runs the package's tests under testmain.Main with a hermetic git environment.
// It runs the test binary as the shim when its first argument is the shim's marker.

package gitshim_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitshim"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// shimMarker is the first argument that makes the test binary run the rest as a git call of the shim.
const shimMarker = "run-as-git-shim"

// dialOutsideAHub fails as the real dial does for a call outside every hub, so it reaches no broker.
func dialOutsideAHub() (gitshim.Broker, error) {
	return creelcli.BrokerClient(nil)
}

func TestMain(m *testing.M) {
	// This dispatch precedes testmain.Main, which exits on a positional first argument.
	if len(os.Args) > 1 && os.Args[1] == shimMarker {
		streams := gitshim.Streams{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
		os.Exit(gitshim.Run(os.Args[2:], streams, dialOutsideAHub))
	}
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
