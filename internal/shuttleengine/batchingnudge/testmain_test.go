// testmain_test.go gives the package's test binary an isolated tmux socket directory.

package batchingnudge_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs the package's tests with an isolated tmux socket directory.
func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
