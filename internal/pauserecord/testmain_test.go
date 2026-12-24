// testmain_test.go holds the TestMain of the package's test binary.
// It is in an external test package, so that the packages it imports may import pauserecord without a cycle.

package pauserecord_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
