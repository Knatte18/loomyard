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

// ResumeAttempt names a recorded attempt whose resume verdict a re-launch applies.
type ResumeAttempt struct {
	// Role names the judge in refusal texts, such as "tackler".
	Role string
	// Dir is the attempt's directory.
	Dir string
	// WayForward is the clause a refusal ends with.
	WayForward string
}

// refusal builds the error that refuses the attempt for the formatted reason.
func (a ResumeAttempt) refusal(format string, args ...any) error {
	return fmt.Errorf("sheddriver: %s attempt %s: %s; %s", a.Role, a.Dir, fmt.Sprintf(format, args...), a.WayForward)
}

// resumeEnvelope is the part of a judge's validated envelope a re-launch reads.
type resumeEnvelope struct {
	Verdict string `json:"verdict"`
	Goto    string `json:"goto"`
	Cause   string `json:"cause"`
}

// readUnapplied reads the attempt's record and the goto row of its validated resume, empty for a resume without one.
// It refuses an attempt that does not read, holds no resume or is already applied.
func (a ResumeAttempt) readUnapplied() (attempt Attempt, target string, err error) {
	attempt, err = ReadAttempt(a.Dir)
	if err != nil {
		return Attempt{}, "", a.refusal("unusable: %v", err)
	}
	envelope, found, err := ReadAttemptEnvelope[resumeEnvelope](a.Dir)
	switch {
	case err != nil:
		return Attempt{}, "", a.refusal("unusable: %v", err)
	case !found:
		return Attempt{}, "", a.refusal("unusable: the %s call left no envelope", a.Role)
	case envelope.Verdict != ResumeVerdict || envelope.Cause != "":
		return Attempt{}, "", a.refusal("unusable: the validated verdict is %q with cause %q, not a resume", envelope.Verdict, envelope.Cause)
	}
	applied, err := AttemptApplied(a.Dir)
	if err != nil {
		return Attempt{}, "", a.refusal("unusable: %v", err)
	}
	if applied {
		return Attempt{}, "", a.refusal("already applied")
	}
	return attempt, envelope.Goto, nil
}

// RelaunchOnAttempt marks the attempt resume names applied and moves the run base addresses to its verdict's goto row.
// The verdict it applies is the call's validated one in envelope.json, never the agent's verdict.yaml.
// The mark and the move happen under one hold of the status lock.
// A resume with no goto leaves the status unchanged.
// When the run already stands at the goto row, no second goto is performed.
// The mark stands only with the move: when the status write fails, the same call can be made again.
// A pause_requested left by an older binary refuses nothing, and is still honoured at the next producer boundary.
func RelaunchOnAttempt(resume ResumeAttempt, base shedengine.RelaunchRequest) error {
	attempt, target, err := resume.readUnapplied()
	if err != nil {
		return err
	}
	request := base
	request.Target = target
	marked, moveWritten := false, false
	request.Admit = func(current shedengine.Status) (bool, error) {
		inEffect, reason := admitRelaunch(current, attempt, target, resume.Role)
		if reason != "" {
			return false, resume.refusal("%s", reason)
		}
		if err := MarkAttemptApplied(resume.Dir); err != nil {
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
		if removeErr := os.Remove(AttemptAppliedPath(resume.Dir)); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			return errors.Join(err, fmt.Errorf("sheddriver: remove the %s attempt's applied mark: %w", resume.Role, removeErr))
		}
	}
	return err
}

// admitRelaunch decides whether a re-launch on attempt may proceed.
// current is the status now, held under the lock.
// target is the verdict's goto row, and role names the judge in refusal texts.
// An unmoved run (same stop key) is admitted unless its pause conditions differ from the recorded ones.
// A moved run is admitted as inEffect when it stands paused at target.
// That holds only when the spawn was followed by goto entries alone, the last naming target.
// In that case only a pause condition present now that the spawn did not record refuses.
// Any other move returns a refusal reason.
// An empty reason with inEffect false is an ordinary admit.
func admitRelaunch(current shedengine.Status, attempt Attempt, target, role string) (inEffect bool, refusal string) {
	paused := fmt.Sprintf("the run was paused since the %s spawned", role)
	if StopKeyOf(current) == attempt.StopKey {
		if current.PauseBefore != attempt.PauseBefore || current.PauseAfter != attempt.PauseAfter {
			return false, paused
		}
		return false, ""
	}
	if !verdictInEffect(current, attempt.StopKey, target) {
		return false, fmt.Sprintf("the run moved since the %s spawned: its stop key is no longer the attempt's", role)
	}
	if (current.PauseBefore != "" && current.PauseBefore != attempt.PauseBefore) || (current.PauseAfter != "" && current.PauseAfter != attempt.PauseAfter) {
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
