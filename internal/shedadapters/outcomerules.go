// outcomerules.go decides what a producer's run ending comes to.
// It holds the rules for a plan executor run, for a lead seat's table and for one attempt of a review or fix half.
// Each rule does no I/O.

package shedadapters

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// websterFacts is what a plan executor run came to.
type websterFacts struct {
	runErr error
	// outcome is the run's reported outcome, read only when runErr is nil.
	outcome string
}

// websterStep is what a plan executor run maps to.
type websterStep int

// The endings of a plan executor run.
const (
	websterHalt websterStep = iota
	websterFail
	websterDone
	websterStuck
	websterUnrecognized
)

// decideWebster says what a plan executor run maps to.
// A run error that only the operator can clear halts, and any other run error fails.
// Without an error the reported outcome decides.
func decideWebster(facts websterFacts) websterStep {
	switch {
	case errors.Is(facts.runErr, websterengine.ErrPendingAuditFindings),
		errors.Is(facts.runErr, websterengine.ErrAutoRebaseline),
		errors.Is(facts.runErr, websterengine.ErrBatchDeadEnd):
		return websterHalt
	case facts.runErr != nil:
		return websterFail
	case facts.outcome == websterOutcomeDone:
		return websterDone
	case facts.outcome == websterOutcomeStuck:
		return websterStuck
	}
	return websterUnrecognized
}

// leadFacts is what a lead seat's table came to.
type leadFacts struct {
	writerEnded bool
	// ended is the lead's ending, with a session that stalled on an API error read as died.
	ended      shuttleengine.Outcome
	outputs    int
	gateFailed bool
	notStarted bool
	startError bool
}

// leadStep is what a lead seat's table maps to.
type leadStep int

// The endings of a lead seat's table.
const (
	leadExitAsWriter leadStep = iota
	leadFailNoOutputs
	leadStuckGate
	leadPass
	leadFailNotStartedWithError
	leadFailNotStarted
	leadFailDied
	leadStuckTimeout
	leadFailUnrecognized
)

// decideLead says what a lead seat's table maps to.
// A writer seat that ended the step decides it, and otherwise the lead's ending does.
func decideLead(facts leadFacts) leadStep {
	if facts.writerEnded {
		return leadExitAsWriter
	}
	switch facts.ended {
	case shuttleengine.OutcomeDone:
		switch {
		case facts.outputs == 0:
			return leadFailNoOutputs
		case facts.gateFailed:
			return leadStuckGate
		}
		return leadPass
	case shuttleengine.OutcomeDied, shuttleengine.OutcomeTimeout:
		switch {
		case facts.notStarted && facts.startError:
			return leadFailNotStartedWithError
		case facts.notStarted:
			return leadFailNotStarted
		case facts.ended == shuttleengine.OutcomeDied:
			return leadFailDied
		}
		return leadStuckTimeout
	}
	return leadFailUnrecognized
}

// halfFacts is what one attempt of a review or fix half, or a resumed one, came to.
type halfFacts struct {
	// ended is the half's ending, with a session that stalled on an API error read as died.
	ended shuttleengine.Outcome
	// attempt numbers the spawned attempt from 1; a resume probe leaves it zero.
	attempt int
	// forkMismatch reports that this run failed on the chair's fork count.
	forkMismatch bool
	// priorForkFail reports that an earlier attempt failed on the chair's fork count.
	priorForkFail bool
	resumeProbe   bool
}

// halfStep is what a half's ending leads to.
type halfStep int

// What one half's ending leads to.
const (
	halfRespawn halfStep = iota
	halfRetry
	halfFailForkRun
	halfAccept
	halfFailAfterFork
	halfFailTwice
	halfUnrecognized
)

// decideHalf says what one half's ending leads to.
// A fork-count mismatch is read before the ending, so a run that failed on it is never accepted.
// A resumed half that failed on it, died or timed out is spawned afresh.
// A spawned half gets one retry.
func decideHalf(facts halfFacts) halfStep {
	switch {
	case facts.forkMismatch && facts.resumeProbe:
		return halfRespawn
	case facts.forkMismatch && facts.attempt == 1:
		return halfRetry
	case facts.forkMismatch:
		return halfFailForkRun
	}
	switch facts.ended {
	case shuttleengine.OutcomeDone:
		return halfAccept
	case shuttleengine.OutcomeDied, shuttleengine.OutcomeTimeout:
		switch {
		case facts.resumeProbe:
			return halfRespawn
		case facts.attempt == 1:
			return halfRetry
		case facts.priorForkFail:
			return halfFailAfterFork
		}
		return halfFailTwice
	}
	return halfUnrecognized
}
