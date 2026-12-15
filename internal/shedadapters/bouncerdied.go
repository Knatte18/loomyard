// bouncerdied.go builds the error of a Bouncer judge run that died with no verdict written.

package shedadapters

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// judgeDiedError is the error of producer's judge run result, which died with no verdict written.
// It wraps shuttleengine.ErrNotStarted for a judge that never came up.
// The driver re-steps that error as a transient agent start.
// It wraps shuttleengine.ErrAgentDied for a judge that died after it started.
func judgeDiedError(producer string, result shuttleengine.Result) error {
	switch {
	case result.NotStarted && result.StartError != "":
		return fmt.Errorf("shedadapters: %s (%s): judge run outcome %s: %w: %s", producer, bouncerEngineLabel, result.Outcome, result.NotStartedCause(), result.StartError)
	case result.NotStarted:
		return fmt.Errorf("shedadapters: %s (%s): judge run outcome %s: %w", producer, bouncerEngineLabel, result.Outcome, result.NotStartedCause())
	}
	return fmt.Errorf("shedadapters: %s (%s): judge run outcome %s: %w", producer, bouncerEngineLabel, result.Outcome, shuttleengine.ErrAgentDied)
}
