// testmain_test.go runs the package's tests under the hermetic git environment and testmain.Main.
// The hermetic git environment keeps the hub-backed integration test off the operator's gitconfig,
// and every temp file lives in the process run directory.
// GOCACHE points at an empty directory, which a go build cache trim refuses,
// so no cleanup run of these tests can reach the operator's build cache.

package cleanupcli

import (
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	cache, err := lymtemp.MkdirTemp("cleanup-gocache-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cleanupcli TestMain: create the stand-in GOCACHE:", err)
		os.Exit(1)
	}
	os.Setenv("GOCACHE", cache)
	os.Exit(testmain.Main(m))
}
