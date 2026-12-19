// testmain_test.go runs the package's tests under testmain.Main and the hermetic git test environment.
// Their temp files live in the process run directory and go with it,
// and the git they spawn reads no operator gitconfig.

package main

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

func TestMain(m *testing.M) {
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
