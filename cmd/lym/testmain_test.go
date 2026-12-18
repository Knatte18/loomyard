// testmain_test.go wires cmd/lym's test binary into the hermetic git test environment.
// gitkit.HermeticGitEnv() runs once before any test, so the e2e tests never inherit the operator's global gitconfig.
// It mutates this process's own environment, which launched child processes inherit by default,
// so the no-daemon guarantee reaches through the launched binary.
// A child copy of the test binary started with wrapperStateEnv set reports its state instead, before any setup runs.

package main

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain reports the process's wrapperState and exits when wrapperStateEnv is set, so no setup changes what it reads.
// Otherwise it runs HermeticGitEnv() before any test spawns git, then runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	if os.Getenv(wrapperStateEnv) != "" {
		os.Exit(reportWrapperState(os.Stdout, os.Stderr))
	}
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
