// testmain_test.go runs the package's tests under testmain.Main.
// Their temp files live in the process run directory and go with it.
// It is an external test package because testmain imports fswatch, which an in-package test file could not import back.

package fswatch_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
