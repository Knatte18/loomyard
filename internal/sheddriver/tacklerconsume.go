// tacklerconsume.go consumes a tackler's resume verdict to re-launch a run:
// it marks the attempt applied and performs the verdict's goto.

package sheddriver

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/shedengine"
)

// ConsumeTacklerAttempt applies the tackler attempt held in attemptDir to the run base addresses.
// The verdict it applies is the call's validated one in envelope.json, never the agent's verdict.yaml.
// It marks the attempt applied and performs the verdict's goto, both under one hold of the status lock.
// When the status write fails, the attempt is left unapplied, so the same call can be made again.
// A resume with no goto leaves the status unchanged.
// When the run already stands at the verdict's goto target, no second goto is performed.
func ConsumeTacklerAttempt(attemptDir string, base shedengine.RelaunchRequest) error {
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("sheddriver: tackler attempt %s: "+format+"; way forward: act on the refused stop as a new stop, or report it in the stop report and the run's parent decides", append([]any{attemptDir}, args...)...)
	}

	attempt, err := ReadTacklerAttempt(attemptDir)
	if err != nil {
		return refuse("unusable: %v", err)
	}
	envelope, found, err := ReadTacklerEnvelope(TacklerEnvelopePath(attemptDir))
	switch {
	case err != nil:
		return refuse("unusable: %v", err)
	case !found:
		return refuse("unusable: the tackler call left no envelope")
	case envelope.Verdict != TacklerVerdictResume || envelope.Cause != "":
		return refuse("unusable: the validated verdict is %q with cause %q, not a resume", envelope.Verdict, envelope.Cause)
	}
	applied, err := TacklerApplied(attemptDir)
	if err != nil {
		return refuse("unusable: %v", err)
	}
	if applied {
		return refuse("already applied")
	}

	return RelaunchOnAttempt(ResumeAttempt{
		Actor:       TacklerRole,
		StopKey:     attempt.StopKey,
		PauseBefore: attempt.PauseBefore,
		PauseAfter:  attempt.PauseAfter,
		Target:      envelope.Goto,
		AppliedPath: tacklerAppliedPath(attemptDir),
		Mark:        func() error { return MarkTacklerApplied(attemptDir) },
		Refuse:      func(reason string) error { return refuse("%s", reason) },
	}, base)
}
