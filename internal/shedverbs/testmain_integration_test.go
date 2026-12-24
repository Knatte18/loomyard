// testmain_integration_test.go gives this package's integration tests a hermetic git environment, since they spawn git.
// A process started from this test binary with the helper-role environment variable runs as that role instead of the tests,
// and one started as a file size limit child runs its one operation instead of the tests.

package shedverbs

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs a helper role or a file size limit child when the binary was started as one.
// Otherwise it runs the tests in a hermetic git environment.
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
