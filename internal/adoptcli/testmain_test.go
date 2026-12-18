// testmain_test.go runs the package's tests under the hermetic git environment and testmain.Main,
// so the hub-backed integration test never reaches the operator's gitconfig,
// and every temp file lives in the process run directory.
// HOME points at a home of its own that holds one Claude login.

package adoptcli

import (
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain seeds the test home before any test reads an account,
// so an adopted worktree on auto resolves to account 1 whatever accounts the machine running the tests registers.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	if err := accountkit.SeedHome(); err != nil {
		fmt.Fprintf(os.Stderr, "adoptcli: %v\n", err)
		if err := lymtemp.Remove(); err != nil {
			fmt.Fprintf(os.Stderr, "adoptcli: %v\n", err)
		}
		os.Exit(1)
	}
	os.Exit(testmain.Main(m))
}
