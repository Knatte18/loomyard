// consume_test.go tests what an arbiter's consumed attempt adds to a re-launch: the text its refusals carry.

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
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestConsumeAttempt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := t.TempDir()
	attemptDir := filepath.Join(root, "arbiter", "attempt-1")
	request := shedengine.RelaunchRequest{
		StatusPath:     filepath.Join(root, "status.json"),
		LockPath:       filepath.Join(root, "scratch", "run.lock"),
		StatusLockPath: filepath.Join(root, "scratch", "status.lock"),
		Producers:      []shedengine.ProducerDef{{Name: "Plan-Write"}, {Name: "Plan-Bouncer"}},
		RunID:          "self",
	}
	status := shedengine.Status{
		CurrentProducer: "Plan-Bouncer",
		State:           shedengine.StateBlocked,
		History:         []shedengine.HistoryEntry{{Producer: "Plan-Write", Outcome: shedengine.Done}},
	}
	if err := os.MkdirAll(filepath.Dir(request.StatusLockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON(request.StatusPath, request.StatusLockPath, status); err != nil {
		t.Fatal(err)
	}
	if err := sheddriver.WriteAttempt(attemptDir, sheddriver.Attempt{Number: 1, StopKey: sheddriver.StopKeyOf(status)}); err != nil {
		t.Fatal(err)
	}

	err := ConsumeAttempt(attemptDir, request)
	for _, want := range []string{"the arbiter call left no envelope", "way forward: report the stop to the run's parent", filepath.Join(attemptDir, "agent", "verdict.yaml")} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ConsumeAttempt() with no envelope error = %v; want it to contain %q", err, want)
		}
	}

	envelope := loomengine.ArbiterEnvelope{Verdict: loomengine.ArbiterVerdictResume, Reason: "safe", Goto: "Plan-Write"}
	if err := sheddriver.WriteAttemptEnvelope(attemptDir, envelope); err != nil {
		t.Fatal(err)
	}
	if err := ConsumeAttempt(attemptDir, request); err != nil {
		t.Fatalf("ConsumeAttempt() = %v; want nil", err)
	}
	if got, _, err := state.ReadJSON[shedengine.Status](request.StatusPath, request.StatusLockPath); err != nil || got.CurrentProducer != "Plan-Write" {
		t.Errorf("status after the re-launch = %+v, %v; want current producer Plan-Write", got, err)
	}
}
