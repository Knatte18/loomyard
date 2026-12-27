// killedverb.go runs a verb in a child of the test binary that dies the moment git moves a branch.

package hubforge

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
)

// The variables that hand a child of the test binary its verb.
const (
	killedVerbEnv = "HUBFORGE_KILLED_VERB"
	// killedVerbDirEnv is the directory the verb is run on.
	killedVerbDirEnv = "HUBFORGE_KILLED_VERB_DIR"
	// killedVerbBranchEnv is the branch whose first move kills the child.
	killedVerbBranchEnv = "HUBFORGE_KILLED_VERB_BRANCH"
)

// killAtMoveHook is the reference-transaction hook that kills a process and the git that runs the hook.
// It takes the full ref name to watch and the process id.
const killAtMoveHook = `#!/bin/sh
[ "$1" = committed ] || exit 0
while read -r old new ref; do
	if [ "$ref" = '%s' ]; then
		kill -9 %d "$PPID"
	fi
done
exit 0
`

// RegisterKilledVerb makes verb the one RunVerbKilledAtMove runs under name, on the directory it is handed.
// Call it from an init function of the test package.
// In a child started for name it runs verb, with fabric's required seams installed, and ends the process.
func RegisterKilledVerb(name string, verb func(dir string) error) {
	if os.Getenv(killedVerbEnv) != name {
		return
	}
	InstallRequiredSeams()
	err := writeKillAtMoveHook(os.Getenv(killedVerbBranchEnv), os.Getpid())
	if err == nil {
		err = verb(os.Getenv(killedVerbDirEnv))
	}
	fmt.Fprintf(os.Stderr, "the verb %s ended with error %v before the branch moved\n", name, err)
	os.Exit(1)
}

// writeKillAtMoveHook installs the hook that kills the process pid once git has moved branch.
func writeKillAtMoveHook(branch string, pid int) error {
	hooksDir, err := gitexec.HooksDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		return err
	}
	script := fmt.Sprintf(killAtMoveHook, "refs/heads/"+branch, pid)
	return os.WriteFile(filepath.Join(hooksDir, "reference-transaction"), []byte(script), 0o755)
}

// RunVerbKilledAtMove runs the verb registered as name on dir in a child of the test binary.
// The child, and the git it runs, are killed right after git first moved branch.
// It fails the test when the child ends in any other way.
func RunVerbKilledAtMove(tb testing.TB, name, dir, branch string) {
	tb.Helper()
	child := execkit.Command(os.Args[0], "-test.run=^$")
	child.Env = append(os.Environ(),
		killedVerbEnv+"="+name, killedVerbDirEnv+"="+dir, killedVerbBranchEnv+"="+branch,
		standalonestate.StateHomeEnv+"="+tb.TempDir())
	output, err := child.CombinedOutput()
	var exit *exec.ExitError
	// A process a signal ended has the exit code -1.
	if !errors.As(err, &exit) || exit.ExitCode() != -1 {
		tb.Fatalf("child running %s on %s = %v; want it killed as %s moved\n%s", name, dir, err, branch, output)
	}
}
