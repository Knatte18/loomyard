// testmain_test.go runs the test binary under tmux isolation, in every build tag set.

package reedengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	os.Exit(testmain.Main(m))
}
