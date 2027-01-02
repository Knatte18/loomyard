// steprules.go holds the decisions on a failed step and on a finished loop child, over facts passed in.

package shedverbs

import (
	"cmp"
	"errors"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// stepRefusal maps the error of a failed step to the kind and message of its refusal.
// A refused locked check and a busy run take busyKind.
// A busy run's message is replaced by busyMessage when one is set.
// Any other error is a producer failure with its own text.
func stepRefusal(err error, busyKind, busyMessage string) (kind, msg string) {
	switch {
	case errors.Is(err, shedengine.ErrLockedCheckRefused):
		return busyKind, err.Error()
	case errors.Is(err, shedengine.ErrShedBusy):
		return busyKind, cmp.Or(busyMessage, err.Error())
	}
	return KindProducer, err.Error()
}

// childFacts is what the loop knows of one finished child when it judges it.
type childFacts struct {
	// success is whether the child left a success envelope, and keepGoing its continue flag.
	success, keepGoing bool
	// conditionPause is whether the step paused the run because a pause condition fired.
	conditionPause bool
	// answered is whether the child left a full envelope.
	answered bool
	// kind and transient are the envelope's kind and transient class.
	kind      string
	transient shedengine.TransientClass
	// restepped is whether the loop already re-stepped since its last success.
	restepped bool
	// classChecked is whether leftToDriver has been read.
	classChecked bool
	// leftToDriver is whether the run's driver settles a failure of the class itself.
	leftToDriver bool
}

// childStop is what the loop does after one child.
type childStop int

// The actions of the loop after one child.
const (
	// childContinue runs the next child.
	childContinue childStop = iota
	// childHalted stops on a run that is no longer to be stepped.
	childHalted
	// childCondition stops on a fired pause condition.
	childCondition
	// childBusy stops because another holder owns the run.
	childBusy
	// childCheckClass asks for leftToDriver to be read, and the facts judged again.
	childCheckClass
	// childRestep runs one more child after a transient failure.
	childRestep
	// childError stops on a step's error.
	childError
	// childInterrupted stops on a child that left no envelope.
	childInterrupted
)

// decideChildStop judges one finished child.
// Every error envelope that is not busy needs the driver's class checked before it is judged.
func decideChildStop(facts childFacts) childStop {
	switch {
	case facts.success && facts.keepGoing:
		return childContinue
	case facts.success && facts.conditionPause:
		return childCondition
	case facts.success:
		return childHalted
	case !facts.answered:
		return childInterrupted
	case facts.kind == KindBusy:
		return childBusy
	case !facts.classChecked:
		return childCheckClass
	case facts.transient != "" && !facts.restepped && !facts.leftToDriver:
		return childRestep
	}
	return childError
}

// PauseAskedByAgent reports whether reason is that of a paused run an agent asked to pause:
// a pause request or a fired pause condition whose label names neither the operator, lym itself nor a piecer.
func PauseAskedByAgent(reason string) bool {
	label, found := strings.CutPrefix(reason, "pause requested by ")
	if !found && IsConditionReason(reason) {
		_, label, found = strings.Cut(reason, ", as requested by ")
	}
	return found && label != agentname.CallerOperator && label != shedengine.CallerShed &&
		!agentname.MatchesRole(label, agentname.RolePiecer)
}

// IsConditionReason reports whether reason is the one a fired pause_before or pause_after condition gives.
func IsConditionReason(reason string) bool {
	return strings.HasPrefix(reason, "paused before ") || strings.HasPrefix(reason, "paused after ")
}
