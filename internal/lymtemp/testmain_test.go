// testmain_test.go runs the package's test binary under testmain.Main.
// It is an external test package so testmain may itself import lymtemp without a cycle.

package lymtemp_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
