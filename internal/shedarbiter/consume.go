// consume.go consumes an arbiter's resume verdict on a re-launch that names its attempt:
// it checks the run against the attempt, marks the attempt applied and performs the verdict's goto.

package shedarbiter

import (
	"fmt"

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

	return sheddriver.RelaunchOnAttempt(sheddriver.ResumeAttempt{
		Actor:       loomengine.ArbiterRole,
		StopKey:     attempt.StopKey,
		PauseBefore: attempt.PauseBefore,
		PauseAfter:  attempt.PauseAfter,
		Target:      envelope.Goto,
		AppliedPath: loomengine.ArbiterAppliedPath(attemptDir),
		Mark:        func() error { return loomengine.MarkArbiterApplied(attemptDir) },
		Refuse:      func(reason string) error { return refuse("%s", reason) },
	}, base)
}
