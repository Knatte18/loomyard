// testmain_test.go runs the test binary under tmux isolation through testmain.Main.
// It carries no build tag, so it compiles into every tag set.

package reedengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
