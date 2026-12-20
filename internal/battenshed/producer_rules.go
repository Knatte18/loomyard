// producer_rules.go holds how the create and teardown producers classify a step's end, as pure functions.

package battenshed

import "errors"

// producerVerdict is what a producer's Call does with a step's end.
type producerVerdict int

const (
	// verdictDone lets the producer go on, which after its last step is Done.
	verdictDone producerVerdict = iota
	// verdictCancelled returns the cancelled-during-run error.
	verdictCancelled
	// verdictHardError returns a mechanism failure as an error.
	verdictHardError
	// verdictStuck is a Stuck outcome with the step's reason.
	verdictStuck
	// verdictLockBusy is a Stuck outcome with the reason of a prime-lock wait that ran out.
	verdictLockBusy
	// verdictHalt is a halting Stuck for a precondition no tackler can settle.
	verdictHalt
)

// createVerdict classifies the end of a create step.
// A cancellation wins over whatever the step returned.
func createVerdict(err error, cancelled bool) producerVerdict {
	var failure *primeLockFailure
	var busy *PrimeLockBusyError
	var precondition *PreconditionError
	switch {
	case cancelled:
		return verdictCancelled
	case err == nil:
		return verdictDone
	case errors.As(err, &failure):
		return verdictHardError
	case errors.As(err, &busy):
		return verdictLockBusy
	case errors.As(err, &precondition):
		return verdictHalt
	}
	return verdictStuck
}

// teardownVerdict classifies the end of a teardown step from its stuck reason and error, the error winning.
func teardownVerdict(reason string, err error) producerVerdict {
	switch {
	case err != nil:
		return verdictHardError
	case reason != "":
		return verdictStuck
	}
	return verdictDone
}
