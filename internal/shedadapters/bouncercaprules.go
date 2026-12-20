// bouncercaprules.go decides how a Bouncer round that has not converged settles.
// It holds the rules for a recorded decision, for an undecided round and for the soft cap.
// Each rule answers the next read its caller makes or the ending it acts on, and does no I/O.

package shedadapters

// unconvergedFacts is what a CONTINUE or CIRCLING round's caller has read of the round's decision.
type unconvergedFacts struct {
	// exists, decision, settled and decisionErr are the decision file read.
	exists      bool
	decision    CirclingDecision
	settled     bool
	decisionErr error

	// capRead reports whether atHardCap was read.
	capRead   bool
	atHardCap bool
}

// unconvergedStep is the next read or the ending of a round that has not converged.
type unconvergedStep int

// The steps of an unconverged round's settlement.
const (
	unconvergedDegradeUnreadable unconvergedStep = iota
	unconvergedUndecided
	unconvergedReadHardCap
	unconvergedRetire
	unconvergedStuck
	unconvergedDegradeSettled
	unconvergedAccept
)

// decideUnconverged maps a round onto its recorded decision.
// A decision file is acted on first, whatever the budget, and an unreadable one degrades.
// With no decision file the round takes the undecided path.
// A recorded continue at or past the hard cap is retired and the round escalates again;
// below the cap it returns Stuck.
// A settled accept degrades rather than settling twice, and a pending one passes the round.
func decideUnconverged(facts unconvergedFacts) unconvergedStep {
	switch {
	case facts.decisionErr != nil:
		return unconvergedDegradeUnreadable
	case !facts.exists:
		return unconvergedUndecided
	case facts.decision == CirclingContinue && !facts.capRead:
		return unconvergedReadHardCap
	case facts.decision == CirclingContinue && facts.atHardCap:
		return unconvergedRetire
	case facts.decision == CirclingContinue:
		return unconvergedStuck
	case facts.settled:
		return unconvergedDegradeSettled
	}
	return unconvergedAccept
}

// undecidedFacts is what the caller has read of a round that has no decision file.
type undecidedFacts struct {
	verdict    bouncerVerdict
	spawned    bool
	autoAccept bool

	// softCapReached says the bounce budget is spent.
	// atHardCap is read only when it is not.
	softCapReached bool
	atHardCap      bool

	// escalated and escalationErr are the escalation record read.
	escalated     bool
	escalationErr error

	// Each Read flag reports whether the value beside it was read.
	blockingRead     bool
	blockingDetail   string
	liveRead         bool
	liveDetail       string
	stalemateRead    bool
	stalemated       bool
	redeferredRead   bool
	redeferredDetail string
}

// undecidedStep is the next read or the ending of a round that has no decision file.
type undecidedStep int

// The steps of an undecided round's settlement.
const (
	undecidedReadBlocking undecidedStep = iota
	undecidedEscalateBlocking
	undecidedReadLiveRed
	undecidedEscalateLiveRed
	undecidedAutoAccept
	undecidedReadStalemate
	undecidedEscalateStalemate
	undecidedReadRedeferred
	undecidedEscalateRedeferred
	undecidedEscalateRecorded
	undecidedSoftCap
	undecidedEscalateCircling
	undecidedContinue
)

// decideUndecided settles a round that has no decision file.
// The round is accepted, escalated, handed to the soft-cap rule or continued.
// The soft-cap window is open when the budget is reached by Shed's count,
// or the round is at or past the hard cap by its number,
// so a round past a new generation that reset Shed's count is still settled by the rule.
// In order:
// first, in an open window, a blocking detail escalates with cause budget.
// Second, auto-accept applies with the soft cap reached, a harvest (spawned) and no escalation record:
// a red or unreadable live state escalates with cause budget, and otherwise the round is accepted automatically.
// Third, a stalemate escalates with cause stalemate, which the round's own stalemate record always answers again.
// Outside the window, so does a carried finding a fixer deferred again in a round with no escalation record.
// Fourth, an open window or a CIRCLING verdict over a round whose escalation record exists or cannot be read escalates:
// the escalation returns the recorded Awaiting, or the unreadable-record Stuck.
// Fifth, an open window runs the soft-cap rule.
// Sixth, a CIRCLING verdict escalates with cause circling, and a CONTINUE continues.
func decideUndecided(facts undecidedFacts) undecidedStep {
	windowOpen := facts.softCapReached || facts.atHardCap
	unrecorded := !facts.escalated && facts.escalationErr == nil
	if windowOpen {
		if !facts.blockingRead {
			return undecidedReadBlocking
		}
		if facts.blockingDetail != "" {
			return undecidedEscalateBlocking
		}
	}
	if facts.softCapReached && facts.autoAccept && facts.spawned && unrecorded {
		switch {
		case !facts.liveRead:
			return undecidedReadLiveRed
		case facts.liveDetail != "":
			return undecidedEscalateLiveRed
		}
		return undecidedAutoAccept
	}
	if !facts.stalemateRead {
		return undecidedReadStalemate
	}
	if facts.stalemated {
		return undecidedEscalateStalemate
	}
	if !windowOpen && unrecorded {
		if !facts.redeferredRead {
			return undecidedReadRedeferred
		}
		if facts.redeferredDetail != "" {
			return undecidedEscalateRedeferred
		}
	}
	circling := facts.verdict == verdictCircling
	switch {
	case (windowOpen || circling) && !unrecorded:
		return undecidedEscalateRecorded
	case windowOpen:
		return undecidedSoftCap
	case circling:
		return undecidedEscalateCircling
	}
	return undecidedContinue
}

// softCapFacts is what the caller has read for the soft-cap rule.
// Each Read flag reports whether the values below it were read.
type softCapFacts struct {
	round   int
	verdict bouncerVerdict

	reviewRead bool
	reviewErr  string

	ledgerRead bool
	ledgerErr  error
	// keys is the ledger's design-wrong key set.
	keys map[string]bool

	liveRead   bool
	liveDetail string

	capRead   bool
	atHardCap bool

	previousDecisionRead bool
	previousExists       bool
	previousDecision     CirclingDecision
	previousDecisionErr  error

	previousLedgerRead bool
	previousLedgerErr  error
	previousKeys       map[string]bool
}

// softCapStep is the next read or the ending of the soft-cap rule.
type softCapStep int

// The steps of the soft-cap rule.
const (
	softCapReadReview softCapStep = iota
	softCapReadLedger
	softCapEscalateUnreadable
	softCapReadLiveRed
	softCapEscalateLiveRed
	softCapAutoAccept
	softCapReadHardCap
	softCapEscalateHardCap
	softCapEscalateCircling
	softCapReadPreviousDecision
	softCapReadPreviousLedger
	softCapAutoContinue
)

// decideSoftCap settles a round in the soft-cap window from the judge's fix tags, in order:
// first, a review that does not parse or a ledger that cannot be read escalates with cause budget:
// every caller reaches this rule through a verdict that already parsed the ledger, so this is a fail-loud guard;
// second, a ledger with no design-wrong entry records an automatic accept.
// That accept writes no escalation record or parent notice.
// A red live gate, or one whose state cannot be read, escalates with cause budget instead;
// third, a round at or past the hard cap escalates with cause hard-cap;
// fourth, a CIRCLING verdict escalates with cause circling, as does a design-wrong key open in both ledgers:
// this round's and the previous round's, when that round's decision is a recorded continue;
// an unreadable previous decision or ledger escalates with cause budget;
// fifth, an automatic continue is recorded.
// Only the immediately previous round is consulted, so a key that was LOW, NIT or mechanical there does not return.
// Every fact comes from files in the run directory, so a harvest and a replay settle alike.
//
// Bound: the rule accepts fixes no reviewer saw only when no open BLOCKING or MEDIUM entry is tagged design-wrong.
// It buys rounds past the soft cap one at a time and never at or past the hard cap.
// A finding the judge mis-tags as mechanical lets an unreviewed design change through.
// The soft-cap window and the decision file's automatic flag bound that.
// So does the carry-over of open findings into `## Open risks`, where the recipe sets it.
func decideSoftCap(facts softCapFacts) softCapStep {
	switch {
	case !facts.reviewRead:
		return softCapReadReview
	case facts.reviewErr != "":
		return softCapEscalateUnreadable
	case !facts.ledgerRead:
		return softCapReadLedger
	case facts.ledgerErr != nil:
		return softCapEscalateUnreadable
	case len(facts.keys) == 0 && !facts.liveRead:
		return softCapReadLiveRed
	case len(facts.keys) == 0 && facts.liveDetail != "":
		return softCapEscalateLiveRed
	case len(facts.keys) == 0:
		return softCapAutoAccept
	case !facts.capRead:
		return softCapReadHardCap
	case facts.atHardCap:
		return softCapEscalateHardCap
	case facts.verdict == verdictCircling:
		return softCapEscalateCircling
	case facts.round < 2:
		return softCapAutoContinue
	case !facts.previousDecisionRead:
		return softCapReadPreviousDecision
	case facts.previousDecisionErr != nil:
		return softCapEscalateUnreadable
	case !facts.previousExists || facts.previousDecision != CirclingContinue:
		return softCapAutoContinue
	case !facts.previousLedgerRead:
		return softCapReadPreviousLedger
	case facts.previousLedgerErr != nil:
		return softCapEscalateUnreadable
	}
	for key := range facts.keys {
		if facts.previousKeys[key] {
			return softCapEscalateCircling
		}
	}
	return softCapAutoContinue
}
