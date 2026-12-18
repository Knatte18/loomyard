// testmain_integration_test.go wires this package's integration test binary into the hermetic git test environment:
// gitkit.HermeticGitEnv() runs once before any test, since loop_arming_integration_test.go builds a real hub through internal/hubforge and therefore spawns git.
// A test process the loop tests start from this same binary carries the helper-role environment variable and runs as that role instead of the tests.
// A binary a test starts as a file size limit child runs its one operation instead of the tests.

package shedverbs

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs a helper role or a file size limit child when the binary was started as one.
// Otherwise it runs HermeticGitEnv before any test spawns git, then the tests under testmain.Main.
func TestMain(m *testing.M) {
	if code, isHelper := runHelperRole(); isHelper {
		os.Exit(code)
	}
	if code, isChild := fsizekit.ServeChild(); isChild {
		os.Exit(code)
	}
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
