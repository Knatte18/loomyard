// conclude.go decides what a half of a round returns, from facts its caller read about the run and the chair.
// The decision does no I/O: it names the result shape, the error and the reads the caller still has to run.

package burlerengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// conclusionRead is one read a caller still has to run before it returns a half's result.
type conclusionRead int

const (
	// readKeepAssistReports copies the reports of the assistants that ended done beside the review file.
	readKeepAssistReports conclusionRead = iota + 1
	// readAcceptReview accepts the review through the cluster audit and the strict parse.
	readAcceptReview
	// readAcceptedReview checks that the review file still holds the accepted bytes.
	readAcceptedReview
)

// conclusionShape is which result a half returns.
type conclusionShape int

const (
	// shapeShared is the part of the result every ending shares.
	shapeShared conclusionShape = iota + 1
	// shapeNotStarted is the result of a chair whose provider never came up.
	shapeNotStarted
	// shapeEmpty is a zero result, returned with an error.
	shapeEmpty
	// shapeFull is the result of a chair that reached done.
	shapeFull
)

// conclusionFacts is what the caller of a half read and classified about its ended run.
// The zero value describes a review half whose chair ran without a run error and is not done.
type conclusionFacts struct {
	// Fix is true for the fix half, and FixFan when that half names a fixer fan.
	Fix, FixFan bool
	// SeatNotStopped, NotStarted and RequirementsUnmet are the classes of RunErr.
	// NotStarted leaves out a setup screen.
	SeatNotStopped, NotStarted, RequirementsUnmet bool
	// RunErr is the error the run returned.
	RunErr error
	// Done is true when the chair's outcome is done.
	Done bool
	// GateFailed is true when the chair's gate ran and failed, for GateReason with GateFindings.
	GateFailed               bool
	GateReason, GateFindings string
	// Audit is the chair's fork audit, and LensCount the number of lenses of the fixer fan.
	Audit     *shuttleengine.ForkAudit
	LensCount int
}

// conclusion is what the caller of a half acts on.
type conclusion struct {
	Shape conclusionShape
	// Err is the error to return with the result.
	Err error
	// TwillRefusal is true when the caller must refuse because the fixer's engine cannot fork.
	TwillRefusal bool
	// AuditRan is true when the fixer's fork audit was computed, with its Warnings and Forks.
	AuditRan bool
	Warnings []string
	Forks    int
	// Reads lists the reads still due, in the order the caller runs them.
	Reads []conclusionRead
}

// factsOfRun classifies a half's run error and reads what its chair reported.
func factsOfRun(chair shuttleengine.Result, runErr error) conclusionFacts {
	facts := conclusionFacts{
		SeatNotStopped:    errors.Is(runErr, seatengine.ErrSeatNotStopped),
		NotStarted:        errors.Is(runErr, shuttleengine.ErrNotStarted) && !errors.Is(runErr, shuttleengine.ErrSetupScreen),
		RequirementsUnmet: errors.Is(runErr, shuttleengine.ErrRequirementsUnmet),
		RunErr:            runErr,
		Done:              chair.Outcome == shuttleengine.OutcomeDone,
		Audit:             chair.ForkAudit,
	}
	if gate := chair.Gate; gate != nil && !gate.Passed {
		facts.GateFailed, facts.GateReason, facts.GateFindings = true, gate.Reason, gate.Findings
	}
	return facts
}

// concludeHalf decides what a half returns, the run error first.
// A seat that could not be stopped outranks a chair that never started.
// A fix fan whose engine lacks the requirements is the twill refusal, and any other run error is a shuttle run error.
// A review then keeps the assistant reports whatever its outcome.
// A half that is not done returns with no error.
// A done fixer of a fix fan is audited next, and a fork violation outranks a failed gate.
// A failed review gate is an error naming its reason, or its findings when it carries none.
// A failed fix gate is returned with no error.
// Otherwise the accepted review is the last read due.
func concludeHalf(f conclusionFacts) conclusion {
	if f.RunErr != nil {
		switch {
		case f.SeatNotStopped:
			return conclusion{Shape: shapeShared, Err: fmt.Errorf("%w: %w", ErrHalfNotStopped, f.RunErr)}
		case f.NotStarted:
			return conclusion{Shape: shapeNotStarted}
		case f.FixFan && f.RequirementsUnmet:
			return conclusion{Shape: shapeEmpty, TwillRefusal: true}
		}
		return conclusion{Shape: shapeEmpty, Err: fmt.Errorf("burler: shuttle run: %w", f.RunErr)}
	}

	var c conclusion
	if !f.Fix {
		c.Reads = append(c.Reads, readKeepAssistReports)
	}
	if !f.Done {
		c.Shape = shapeShared
		return c
	}
	c.Shape = shapeFull

	if f.FixFan {
		c.AuditRan = true
		c.Warnings, c.Forks, c.Err = auditFixRound(f.Audit, f.LensCount)
		if c.Err != nil {
			return c
		}
	}
	if f.GateFailed {
		if !f.Fix {
			reason := f.GateReason
			if reason == "" {
				reason = f.GateFindings
			}
			c.Err = fmt.Errorf("burler: the reviewer reached done but its review gate failed, so the round has no verdict: %s", reason)
		}
		return c
	}

	if f.Fix {
		c.Reads = append(c.Reads, readAcceptedReview)
	} else {
		c.Reads = append(c.Reads, readAcceptReview)
	}
	return c
}
