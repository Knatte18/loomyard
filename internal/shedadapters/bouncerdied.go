// bouncerdied.go builds the error of a Bouncer judge run that died with no verdict written.

package shedadapters

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// judgeDiedError is the error of producer's judge run result, which died or ended api-error with no verdict written.
// It wraps shuttleengine.ErrNotStarted for a judge that never came up.
// The driver re-steps that error as a transient agent start.
// It wraps shuttleengine.ErrAgentDied for a judge that ended after it started.
// One stalled on an API error also wraps shuttleengine.ErrAgentDiedOnAPIError.
func judgeDiedError(producer string, result shuttleengine.Result) error {
	// A not-started api-error end is a rejected model or a spent skill-load hold.
	// Re-stepping an agent start mends neither.
	notStarted := result.NotStarted && result.Outcome != shuttleengine.OutcomeAPIError
	switch {
	case notStarted && result.StartError != "":
		return fmt.Errorf("shedadapters: %s (%s): judge run outcome %s: %w: %s", producer, bouncerEngineLabel, result.Outcome, result.NotStartedCause(), result.StartError)
	case notStarted:
		return fmt.Errorf("shedadapters: %s (%s): judge run outcome %s: %w", producer, bouncerEngineLabel, result.Outcome, result.NotStartedCause())
	}
	return fmt.Errorf("shedadapters: %s (%s): judge run outcome %s: %w", producer, bouncerEngineLabel, result.Outcome, diedError(result))
}
