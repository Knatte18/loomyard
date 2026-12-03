// testmain_test.go runs the package's tests under tmuxkit.Main.
// HOME points at a home of the tests' own that holds one Claude login.

package gatefixer

import (
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// TestMain seeds the test home before any test reads an account, then runs the tests under tmuxkit.Main.
// The real Claude engine's account switch then reads the home's account.
// The accounts registered on the machine running the tests play no part.
func TestMain(m *testing.M) {
	if err := accountkit.SeedHome(); err != nil {
		fmt.Fprintf(os.Stderr, "gatefixer: %v\n", err)
		if err := lymtemp.Remove(); err != nil {
			fmt.Fprintf(os.Stderr, "gatefixer: %v\n", err)
		}
		os.Exit(1)
	}
	os.Exit(tmuxkit.Main(m))
}
