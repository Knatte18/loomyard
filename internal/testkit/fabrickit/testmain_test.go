// testmain_test.go keeps the package's test temp files in the process run directory,
// so they go with it.

package fabrickit_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
