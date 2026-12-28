// testmain_test.go runs the test binary under tmux isolation, in every build tag set.
// It also runs the body of a child process that a test starts from this binary.

package reedengine

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// childBodyEnv names the child body this process runs in place of the tests.
const childBodyEnv = "LYM_REEDENGINE_TEST_CHILD"

// childBodies holds the body of each child process a test may start, by the value of childBodyEnv.
var childBodies = map[string]func(){}

func TestMain(m *testing.M) {
	if body, ok := childBodies[os.Getenv(childBodyEnv)]; ok {
		body()
		os.Exit(0)
	}
	os.Exit(testmain.Main(m))
}
