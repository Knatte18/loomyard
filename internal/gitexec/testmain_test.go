// testmain_test.go wires the package's test binary into the hermetic git test environment.
// gitkit.HermeticGitEnv() runs once before any test.
// It keeps gitexec's git-spawning fixtures from inheriting the operator's global gitconfig.
// The binary also runs under tmux isolation through testmain.Main.
// Run with tenter's name as its first argument, the binary runs tenter's command, as the lym binary does.
// This file is in the external package gitexec_test.

package gitexec_test

import (
	"os"
	"testing"

	"github.com/Knatte18/tenter/cli"
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

// TestMain runs gitkit.HermeticGitEnv() before any test spawns git, then runs the tests under testmain.Main.
// A first argument naming tenter runs tenter's command instead.
// A test can then run git under tenter's freeze verb through this binary.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == tenting.Program {
		parent := &cobra.Command{Use: tenting.HostCommand, SilenceErrors: true, SilenceUsage: true}
		parent.AddCommand(cli.Command())
		parent.SetArgs(os.Args[1:])
		os.Exit(cli.ExitStatus(parent.Execute()))
	}
	gitkit.HermeticGitEnv()
	os.Exit(testmain.Main(m))
}
