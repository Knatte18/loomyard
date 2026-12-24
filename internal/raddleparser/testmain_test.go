// testmain_test.go runs the package's tests with their temp files in the process run directory,
// so the files go with that directory.

package raddleparser

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
