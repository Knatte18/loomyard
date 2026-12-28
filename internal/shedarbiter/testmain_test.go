// testmain_test.go sets up the package's test run, whose temp files live in the process run directory and go with it.

package shedarbiter

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
