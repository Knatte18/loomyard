// relaunch.go re-launches a run on a recorded judge attempt:
// it decides whether the re-launch may proceed, and marks the attempt applied with the move.

package sheddriver

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// ResumeAttempt is a recorded attempt whose resume verdict a re-launch applies.
type ResumeAttempt struct {
	// Actor names the judge in refusal texts, such as "tackler".
	Actor string
	// StopKey, PauseBefore and PauseAfter are the stop key and pause conditions the attempt recorded at spawn.
	StopKey     StopKey
	PauseBefore string
	PauseAfter  string
	// Target is the verdict's goto row, empty for a resume that continues where the run stands.
	Target string
	// AppliedPath is the applied mark, which Mark writes.
	AppliedPath string
	Mark        func() error
	// Refuse returns the refusal that carries reason.
	Refuse func(reason string) error
}

// RelaunchOnAttempt marks attempt applied and moves the run base addresses to its target.
// Both happen under one hold of the status lock.
// The caller has checked that the attempt is not yet applied.
// When the run already stands at the target, no second goto is performed.
// The mark stands only with the move: when the status write fails, the mark is removed again.
func RelaunchOnAttempt(attempt ResumeAttempt, base shedengine.RelaunchRequest) error {
	request := base
	request.Target = attempt.Target
	marked, moveWritten := false, false
	request.Admit = func(current shedengine.Status) (bool, error) {
		inEffect, reason := admitRelaunch(current, attempt.StopKey, attempt.PauseBefore, attempt.PauseAfter, attempt.Target, attempt.Actor)
		if reason != "" {
			return false, attempt.Refuse(reason)
		}
		if err := attempt.Mark(); err != nil {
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
	_, err := shedengine.Relaunch(request)
	if err != nil && marked && !moveWritten {
		if removeErr := os.Remove(attempt.AppliedPath); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			return errors.Join(err, fmt.Errorf("sheddriver: remove the %s attempt's applied mark: %w", attempt.Actor, removeErr))
		}
	}
	return err
}

// admitRelaunch decides whether a re-launch on a recorded attempt may proceed.
// current is the status now, held under the lock.
// key, pauseBefore and pauseAfter are the stop key and pause conditions the attempt recorded at spawn.
// target is the verdict's goto row, and actor names the spawner in refusal texts.
// An unmoved run (same stop key) is admitted unless its pause conditions differ from the recorded ones.
// A moved run is admitted as inEffect when it stands paused at target.
// That holds only when the spawn was followed by goto entries alone, the last naming target.
// In that case only a pause condition present now that the spawn did not record refuses.
// Any other move returns a refusal reason.
// An empty reason with inEffect false is an ordinary admit.
func admitRelaunch(current shedengine.Status, key StopKey, pauseBefore, pauseAfter, target, actor string) (inEffect bool, refusal string) {
	paused := fmt.Sprintf("the run was paused since the %s spawned", actor)
	if StopKeyOf(current) == key {
		if current.PauseBefore != pauseBefore || current.PauseAfter != pauseAfter {
			return false, paused
		}
		return false, ""
	}
	if !verdictInEffect(current, key, target) {
		return false, fmt.Sprintf("the run moved since the %s spawned: its stop key is no longer the attempt's", actor)
	}
	if (current.PauseBefore != "" && current.PauseBefore != pauseBefore) || (current.PauseAfter != "" && current.PauseAfter != pauseAfter) {
		return false, paused
	}
	return true, ""
}

// verdictInEffect reports whether current stands paused at target.
// Only goto entries may have been added since the stop key was taken, the last of them naming target.
func verdictInEffect(current shedengine.Status, key StopKey, target string) bool {
	if target == "" || current.CurrentProducer != target || current.State != shedengine.StatePaused || len(current.History) <= key.HistoryLength {
		return false
	}
	added := current.History[key.HistoryLength:]
	for _, entry := range added {
		if entry.Outcome != shedengine.OutcomeGoto {
			return false
		}
	}
	return added[len(added)-1].Producer == target
}
