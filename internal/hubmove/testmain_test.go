// testmain_test.go runs the package's tests under the hermetic git environment, a seeded test home and testmain.Main.

package hubmove_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain seeds the test home first, so a move finds the agents' sessions of that home and none of this machine's.
func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	if err := accountkit.SeedHome(); err != nil {
		fmt.Fprintf(os.Stderr, "hubmove: %v\n", err)
		if err := lymtemp.Remove(); err != nil {
			fmt.Fprintf(os.Stderr, "hubmove: %v\n", err)
		}
		os.Exit(1)
	}
	os.Exit(testmain.Main(m))
}
