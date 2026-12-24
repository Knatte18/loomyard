// bouncerdecisionrules.go decides how a Bouncer round with a finding the parent rules on is routed.
// It also decides how a recorded accept or continue for that round settles.
// Each rule answers the next read or the ending, and does no I/O.

package shedadapters

// decisionRouteFacts is what has been read to route a judged round to the parent.
// Each Read flag reports whether the values below it were read.
type decisionRouteFacts struct {
	escalateDecisions bool

	findingsRead bool
	findingCount int
	findingsErr  error

	escalationRead bool
	escalated      bool
	cause          EscalationCause
	escalationErr  error

	decisionRead  bool
	decided       bool
	decision      CirclingDecision
	decisionCause EscalationCause
	settled       bool
	decisionErr   error
}

// decisionRouteStep is the next read or the ending of the routing of a judged round.
type decisionRouteStep int

// The steps of a judged round's routing.
const (
	decisionRoutePass decisionRouteStep = iota
	decisionRouteReadFindings
	decisionRouteReadEscalation
	decisionRouteReadDecision
	decisionRouteDegradeUnreadable
	decisionRouteEscalate
	decisionRouteContinue
	decisionRouteAccept
)

// decideDecisionRoute returns the next read or the ending of the routing of a judged round.
// The round is passed over when decision escalation is off.
// It is also passed over when its review holds no finding the parent rules on or cannot be read.
// The same holds when its escalation record cannot be read or has another cause.
// An unreadable decision file degrades a round that carries the record, and passes over one that does not.
// A decision of another cause and a settled accept pass the round over.
// Otherwise an undecided round escalates, and a recorded continue or accept is settled.
func decideDecisionRoute(facts decisionRouteFacts) decisionRouteStep {
	switch {
	case !facts.escalateDecisions:
		return decisionRoutePass
	case !facts.findingsRead:
		return decisionRouteReadFindings
	case facts.findingsErr != nil || facts.findingCount == 0:
		return decisionRoutePass
	case !facts.escalationRead:
		return decisionRouteReadEscalation
	case facts.escalationErr != nil || (facts.escalated && facts.cause != EscalationDecision):
		return decisionRoutePass
	case !facts.decisionRead:
		return decisionRouteReadDecision
	case facts.decisionErr != nil && facts.escalated:
		return decisionRouteDegradeUnreadable
	case facts.decisionErr != nil:
		return decisionRoutePass
	case !facts.decided:
		return decisionRouteEscalate
	case facts.decisionCause != EscalationDecision || (facts.decision == CirclingAccept && facts.settled):
		return decisionRoutePass
	case facts.decision == CirclingContinue:
		return decisionRouteContinue
	}
	return decisionRouteAccept
}

// decisionAcceptFacts is what has been read to settle a recorded accept of a decision escalation.
type decisionAcceptFacts struct {
	// refusal says why the accept does not pass the round yet, and is empty when it does.
	refusal string
	verdict bouncerVerdict
	// openKeys are the ledger's open BLOCKING keys of a class other than decision.
	openKeys []string

	// Each Read flag reports whether the value beside it was read.
	budgetRead    bool
	budgetReached bool
	capRead       bool
	atHardCap     bool
}

// decisionAcceptStep is the next read or the ending of a recorded accept.
type decisionAcceptStep int

// The steps of a recorded accept.
const (
	decisionAcceptHold decisionAcceptStep = iota
	decisionAcceptPass
	decisionAcceptReadBudget
	decisionAcceptRejudge
	decisionAcceptReadHardCap
	decisionAcceptRetire
	decisionAcceptHalt
)

// decideDecisionAccept returns the next read or the ending of a recorded accept.
// An admitted accept passes the round.
// A CONTINUE or CIRCLING verdict with open BLOCKING keys of another class holds it instead.
// A refused accept is re-judged below the budget.
// At the budget it is retired and escalated again below the hard cap, and halts the run at or past it.
func decideDecisionAccept(facts decisionAcceptFacts) decisionAcceptStep {
	switch {
	case facts.refusal == "" && facts.verdict != verdictConverged && len(facts.openKeys) > 0:
		return decisionAcceptHold
	case facts.refusal == "":
		return decisionAcceptPass
	case !facts.budgetRead:
		return decisionAcceptReadBudget
	case !facts.budgetReached:
		return decisionAcceptRejudge
	case !facts.capRead:
		return decisionAcceptReadHardCap
	case !facts.atHardCap:
		return decisionAcceptRetire
	}
	return decisionAcceptHalt
}

// decisionContinueFacts is what has been read to settle a recorded continue of a decision escalation.
type decisionContinueFacts struct {
	// refusal says why the round is re-judged instead of continued, and is empty when it continues.
	refusal string

	// capRead reports whether atHardCap was read.
	capRead   bool
	atHardCap bool
}

// decisionContinueStep is the next read or the ending of a recorded continue.
type decisionContinueStep int

// The steps of a recorded continue.
const (
	decisionContinueRejudge decisionContinueStep = iota
	decisionContinueReadHardCap
	decisionContinueRetire
	decisionContinueNextRound
)

// decideDecisionContinue returns the next read or the ending of a recorded continue.
// A refused continue is re-judged.
// At or past the hard cap the continue is retired and the round escalates again;
// below it the next round starts.
func decideDecisionContinue(facts decisionContinueFacts) decisionContinueStep {
	switch {
	case facts.refusal != "":
		return decisionContinueRejudge
	case !facts.capRead:
		return decisionContinueReadHardCap
	case facts.atHardCap:
		return decisionContinueRetire
	}
	return decisionContinueNextRound
}
