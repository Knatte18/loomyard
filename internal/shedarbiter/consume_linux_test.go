// consume_linux_test.go covers a re-launch whose status write fails, under a file size limit only Linux sets.
// A child of the test binary makes the limited write, so the limit binds no other write of the test process.

package shedarbiter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// consumeAttemptOperation names the child operation that consumes the attempt under its root's arbiter directory.
const consumeAttemptOperation = "consume-arbiter-attempt"

func init() {
	fsizekit.Register(consumeAttemptOperation, func(root string) error {
		return ConsumeAttempt(arbiterAttemptDirAt(root), relaunchRequestAt(root))
	})
}

// arbiterAttemptDirAt returns the directory of arbiter attempt 1 under root.
func arbiterAttemptDirAt(root string) string {
	return filepath.Join(root, "arbiter", "attempt-1")
}

// relaunchRequestAt returns a re-launch request over the status file and locks under root.
func relaunchRequestAt(root string) shedengine.RelaunchRequest {
	return shedengine.RelaunchRequest{
		StatusPath:     filepath.Join(root, "status.json"),
		LockPath:       filepath.Join(root, "scratch", "run.lock"),
		StatusLockPath: filepath.Join(root, "scratch", "status.lock"),
		Producers:      []shedengine.ProducerDef{{Name: "Plan-Write"}, {Name: "Plan-Bouncer"}},
		RunID:          "self",
	}
}

// TestConsumeAttempt_FailedStatusWriteLeavesTheAttemptUnapplied fails the status write that performs the verdict's goto.
// The attempt carries no applied mark afterwards, so a retry consumes it and moves the run.
func TestConsumeAttempt_FailedStatusWriteLeavesTheAttemptUnapplied(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	root := t.TempDir()
	request := relaunchRequestAt(root)
	attemptDir := arbiterAttemptDirAt(root)
	status := shedengine.Status{
		CurrentProducer: "Plan-Bouncer",
		State:           shedengine.StateBlocked,
		History:         []shedengine.HistoryEntry{{Producer: "Plan-Write", Outcome: shedengine.Done}, {Producer: "Plan-Bouncer", Outcome: shedengine.Done}},
	}
	if err := os.MkdirAll(filepath.Dir(request.StatusLockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON(request.StatusPath, request.StatusLockPath, status); err != nil {
		t.Fatal(err)
	}
	if err := loomengine.WriteArbiterAttempt(attemptDir, loomengine.ArbiterAttempt{Number: 1, StopKey: sheddriver.StopKeyOf(status)}); err != nil {
		t.Fatal(err)
	}
	envelope := loomengine.ArbiterEnvelope{Verdict: loomengine.ArbiterVerdictResume, Reason: "safe", Goto: "Plan-Write"}
	if err := loomengine.WriteArbiterEnvelope(loomengine.ArbiterEnvelopePath(attemptDir), envelope); err != nil {
		t.Fatal(err)
	}

	if got := runUnderFileSizeLimit(t, consumeAttemptOperation, 16, root); got == "" {
		t.Fatal("ConsumeAttempt() under the file size limit = nil; want the status write's error")
	}
	if applied, err := loomengine.ArbiterApplied(attemptDir); err != nil || applied {
		t.Errorf("ArbiterApplied() after the failed status write = %v, %v; want false, nil", applied, err)
	}
	if err := ConsumeAttempt(attemptDir, request); err != nil {
		t.Fatalf("ConsumeAttempt() retried = %v; want nil", err)
	}
	got, _, err := state.ReadJSON[shedengine.Status](request.StatusPath, request.StatusLockPath)
	if err != nil || got.CurrentProducer != "Plan-Write" {
		t.Errorf("status after the retry = %+v, %v; want current producer Plan-Write", got, err)
	}
}

// runUnderFileSizeLimit runs the operation registered as name on dir in a child of the test binary.
// The child runs under a file size limit of limitBytes.
// It returns the text of the error the operation returned, empty for nil.
func runUnderFileSizeLimit(t *testing.T, name string, limitBytes uint64, dir string) string {
	t.Helper()
	cmd := execkit.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), fsizekit.ChildEnviron(name, limitBytes, dir)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("child running %s under a %d-byte file size limit: %v\n%s", name, limitBytes, err, stderr.String())
	}
	return string(out)
}
