// seam.go builds the sheddriver.ArbiterSeam a recipe's Go driver takes, over the arbiter call.

package shedarbiter

import (
	"time"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/sheddriver"
)

// Seam builds the arbiter seam a recipe's driver takes, over deps, for the run runID.
// EscalationPending reports whether escalationEligible, the recipe's own reading, admits an awaiting stop at a producer.
// Judge runs the arbiter call on the stop the driver's request names, with its case brief or tackler's hand-back;
// it maps the settled envelope onto the outcome the driver reads, with role loomengine.ArbiterRole.
// A resume records each of its rulings in the run's decision record.
// It carries the call's deferred-findings note, when the call leaves one, then the note of each ruling's follow-up work.
// AttemptEnvelope reads the stop envelope path and the spawn time an attempt directory recorded.
func Seam(deps Deps, runID string, escalationEligible func(producer string) bool) *sheddriver.ArbiterSeam {
	return &sheddriver.ArbiterSeam{
		EscalationPending: func(producer string) (bool, error) {
			return escalationEligible(producer), nil
		},
		Judge: func(request sheddriver.ArbiterRequest) (sheddriver.ArbiterOutcome, error) {
			call, err := NewCall(deps, Input{
				RunID: runID, EnvelopePath: request.EnvelopePath, ReportPath: request.ReportPath,
				CaseBriefPath: request.CaseBriefPath, HandBackPath: request.HandBackPath,
			})
			if err != nil {
				return sheddriver.ArbiterOutcome{}, err
			}
			envelope, err := call.Settle()
			if err != nil {
				return sheddriver.ArbiterOutcome{}, err
			}
			outcome := sheddriver.ArbiterOutcome{
				Resume:      envelope.Verdict == loomengine.ArbiterVerdictResume,
				Reason:      envelope.Reason,
				Question:    envelope.Question,
				Goto:        envelope.Goto,
				Cause:       envelope.Cause,
				Attempt:     envelope.Attempt,
				AttemptDir:  envelope.AttemptDir,
				VerdictPath: envelope.VerdictPath,
				Verdict:     envelope.Verdict,
				Role:        loomengine.ArbiterRole,
				Commits:     envelope.Commits,
			}
			if outcome.Resume {
				deferred, err := call.DeferredNote()
				if err != nil {
					return sheddriver.ArbiterOutcome{}, err
				}
				if deferred != nil {
					outcome.Notes = append(outcome.Notes, *deferred)
				}
				followUps, err := call.SettleRulings(envelope.Rulings)
				if err != nil {
					return sheddriver.ArbiterOutcome{}, err
				}
				outcome.Notes = append(outcome.Notes, followUps...)
			}
			return outcome, nil
		},
		AttemptEnvelope: func(attemptDir string) (string, time.Time, error) {
			attempt, err := loomengine.ReadArbiterAttempt(attemptDir)
			return attempt.EnvelopePath, attempt.SpawnedAt, err
		},
	}
}
