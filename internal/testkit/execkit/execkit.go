// Package execkit builds the commands a test starts itself, and counts each one as a process of the test binary's run.
//
// A test that starts a program other than git takes its command from Command or CommandContext, never from os/exec,
// so the cost measurement counts the process.
// A package the kit imports, directly or through another, cannot import it from its in-package tests.
// Those tests keep os/exec.
// A command counts once it is built, as the one process it starts.
// git takes no command from the kit: the cost measurement counts every git process from its own trace events,
// so a git command built here would count twice.
// A process the code under test starts stays out of the kit's reach.
//
// It is exempt from the Testkit Invariant's spawn-import rule, within these bounds.
// It builds commands and starts none itself.
package execkit

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/testkit/costkit"
)

// gitProgram is git's program name, which the kit refuses.
const gitProgram = "git"

// Command returns the command that runs name with args, as exec.Command does, and counts its process.
// It panics when name is git.
func Command(name string, args ...string) *exec.Cmd {
	refuseGit(name)
	costkit.CountProcess()
	return exec.Command(name, args...)
}

// CommandContext returns the command that runs name with args, as exec.CommandContext does, and counts its process.
// ctx kills the process when it is done before the process ends.
// It panics when name is git.
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	refuseGit(name)
	costkit.CountProcess()
	return exec.CommandContext(ctx, name, args...)
}

// refuseGit panics when name runs git, whose processes the cost measurement already counts.
func refuseGit(name string) {
	if strings.TrimSuffix(filepath.Base(name), ".exe") == gitProgram {
		panic(fmt.Sprintf("execkit: %s runs git, whose processes the cost measurement counts itself; build it with os/exec", name))
	}
}
