// consume.go consumes an arbiter's resume verdict on a re-launch that names its attempt:
// it checks the run against the attempt, marks the attempt applied and performs the verdict's goto.

package shedarbiter

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// ConsumeAttempt applies the arbiter attempt held in attemptDir to the run base addresses.
// It reads the attempt record and the call's validated envelope.json, never the agent's verdict.yaml.
// It marks the attempt applied and performs the goto to the envelope's target.
// When the run already stands at that target, no second goto is performed.
// A pause_requested left by an older binary does not refuse the attempt,
// and it is still honoured at the next producer boundary.
func ConsumeAttempt(attemptDir string, base shedengine.RelaunchRequest) error {
	verdictPath := loomengine.ArbiterVerdictPath(attemptDir)
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("loom: arbiter attempt %s: "+format+"; way forward: report the stop to the run's parent in the stop report, quoting the verdict at %s, and the parent decides", append(append([]any{attemptDir}, args...), verdictPath)...)
	}

	attempt, err := loomengine.ReadArbiterAttempt(attemptDir)
	if err != nil {
		return refuse("unusable: %v", err)
	}
	envelope, found, err := loomengine.ReadArbiterEnvelope(loomengine.ArbiterEnvelopePath(attemptDir))
	switch {
	case err != nil:
		return refuse("unusable: %v", err)
	case !found:
		return refuse("unusable: the arbiter verb left no envelope")
	case envelope.Verdict != loomengine.ArbiterVerdictResume || envelope.Cause != "":
		return refuse("unusable: the validated verdict is %q with cause %q, not a resume", envelope.Verdict, envelope.Cause)
	}
	applied, err := loomengine.ArbiterApplied(attemptDir)
	if err != nil {
		return refuse("unusable: %v", err)
	}
	if applied {
		return refuse("already applied")
	}

	request := base
	request.Target = envelope.Goto
	marked, moveWritten := false, false
	request.Admit = func(current shedengine.Status) (bool, error) {
		inEffect, reason := sheddriver.AdmitRelaunch(current, attempt.StopKey, attempt.PauseBefore, attempt.PauseAfter, request.Target, "arbiter")
		if reason != "" {
			return false, refuse("%s", reason)
		}
		if err := loomengine.MarkArbiterApplied(attemptDir); err != nil {
			return false, err
		}
		marked = true
		return inEffect, nil
	}
	// A call to Admitted means the move is written, so an error after it leaves the move and its mark standing.
	admitted := base.Admitted
	request.Admitted = func(target string) error {
		moveWritten = true
		if admitted == nil {
			return nil
		}
		return admitted(target)
	}
	_, err = shedengine.Relaunch(request)
	if err != nil && marked && !moveWritten {
		if removeErr := os.Remove(loomengine.ArbiterAppliedPath(attemptDir)); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			return errors.Join(err, fmt.Errorf("loom: remove the applied mark of arbiter attempt %s: %w", attemptDir, removeErr))
		}
	}
	return err
}
