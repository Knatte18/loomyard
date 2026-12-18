// testmain_test.go runs the package's test binary under testmain.Main.
// It is an external test package so tmuxkit may itself import pauserecord without a cycle.

package pauserecord_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
