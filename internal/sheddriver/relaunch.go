// relaunch.go re-launches a run on the resume verdict of a recorded judge attempt:
// it decides whether the re-launch may proceed, marks the attempt applied and performs the verdict's goto.

package sheddriver

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// AttemptResume is a resume verdict to apply to a run, with what its attempt recorded at spawn.
// Every field is required, except that Target is empty for a resume that leaves the run where it stands.
type AttemptResume struct {
	StopKey     StopKey
	PauseBefore string
	PauseAfter  string
	// Target is the verdict's goto row.
	Target string
	// Actor names the spawner in refusal texts.
	Actor string
	// Refuse returns the error of a refused resume, given the reason.
	Refuse func(reason string) error
	// Mark writes the applied mark, the file at MarkPath.
	Mark     func() error
	MarkPath string
}

// RelaunchAttempt applies resume to the run base addresses.
// It marks the attempt applied before it performs the goto, both under one hold of the status lock.
// An error that leaves no move written leaves the attempt unapplied.
// When the run already stands at the target, no second goto is performed.
func RelaunchAttempt(resume AttemptResume, base shedengine.RelaunchRequest) error {
	request := base
	request.Target = resume.Target
	marked, moveWritten := false, false
	request.Admit = func(current shedengine.Status) (bool, error) {
		inEffect, reason := AdmitRelaunch(current, resume.StopKey, resume.PauseBefore, resume.PauseAfter, resume.Target, resume.Actor)
		if reason != "" {
			return false, resume.Refuse(reason)
		}
		if err := resume.Mark(); err != nil {
			return false, err
		}
		marked = true
		return inEffect, nil
	}
	// A call to Admitted means the move is written, so an error after it leaves the move and its mark standing.
	request.Admitted = func(target string) error {
		moveWritten = true
		if base.Admitted == nil {
			return nil
		}
		return base.Admitted(target)
	}
	_, err := shedengine.Relaunch(request)
	if err != nil && marked && !moveWritten {
		if removeErr := os.Remove(resume.MarkPath); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			return errors.Join(err, fmt.Errorf("sheddriver: remove the applied mark %s: %w", resume.MarkPath, removeErr))
		}
	}
	return err
}

// AdmitRelaunch decides whether a re-launch on a recorded attempt may proceed.
// current is the status now, held under the lock.
// key, pauseBefore and pauseAfter are the stop key and pause conditions the attempt recorded at spawn.
// target is the verdict's goto row, and actor names the spawner in refusal texts.
// An unmoved run (same stop key) is admitted unless its pause conditions differ from the recorded ones.
// A moved run is admitted as inEffect when it stands paused at target.
// That holds only when the spawn was followed by goto entries alone, the last naming target.
// In that case only a pause condition present now that the spawn did not record refuses.
// Any other move returns a refusal reason.
// An empty reason with inEffect false is an ordinary admit.
func AdmitRelaunch(current shedengine.Status, key StopKey, pauseBefore, pauseAfter, target, actor string) (inEffect bool, refusal string) {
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
