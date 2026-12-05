// testmain_test.go runs the package's tests under tmuxkit.Main.
// Every temp file lives in the process run directory.
// A copy of the test binary run with the child variable set runs the child body it names instead.

package areaengine_test

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// childEnv names the variable that turns the test binary into the child-process body it names.
const childEnv = "AREAENGINE_CHILD"

// childBodies holds the child-process bodies by name; a file only one platform compiles adds its own.
var childBodies = map[string]func() int{}

func TestMain(m *testing.M) {
	if body := childBodies[os.Getenv(childEnv)]; body != nil {
		os.Exit(body())
	}
	os.Exit(tmuxkit.Main(m))
}
