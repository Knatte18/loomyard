// execkit_test.go checks that each command the kit builds counts as one process of the run.
// It spawns the true program.

package execkit_test

import (
	"context"
	"os/exec"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/costkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommand_CountsEachCommandAsOneProcess is not parallel: the count it reads is the whole binary's.
func TestCommand_CountsEachCommandAsOneProcess(t *testing.T) {
	tiergate.Require(t, 1)
	program, err := exec.LookPath("true")
	if err != nil {
		t.Skip("true not found on PATH")
	}
	before := costkit.Snapshot().Processes

	if err := execkit.Command(program).Run(); err != nil {
		t.Fatalf("run %s: %v", program, err)
	}
	if err := execkit.CommandContext(context.Background(), program).Run(); err != nil {
		t.Fatalf("run %s under a context: %v", program, err)
	}

	if got := costkit.Snapshot().Processes; got != before+2 {
		t.Errorf("Snapshot().Processes = %d after two commands; want %d", got, before+2)
	}
}
