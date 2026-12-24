// testmain_test.go is the package's test entry point.
// HOME points at a home of the tests' own that holds one Claude login.

package gatefixer

import (
	"fmt"
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests with a seeded test home.
// Even the real Claude engine's account switch reads that home's account,
// so the accounts registered on the machine running the tests play no part.
func TestMain(m *testing.M) {
	if err := accountkit.SeedHome(); err != nil {
		fmt.Fprintf(os.Stderr, "gatefixer: %v\n", err)
		if err := lymtemp.Remove(); err != nil {
			fmt.Fprintf(os.Stderr, "gatefixer: %v\n", err)
		}
		os.Exit(1)
	}
	os.Exit(testmain.Main(m))
}
