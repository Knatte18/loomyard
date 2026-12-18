// stopclass.go declares the stop classes, autonomy levels, verdicts, the settlement table and Settle, which reads it.

package stopclass

import "fmt"

// Class names one row of the settlement table: a kind of stop a run can reach.
// Its value is the stamp a halt records as its class.
type Class string

// The stop classes, one per row of the settlement table.
const (
	// ClassBoardClaim is a board claim push origin refused over a moved ref at Worktree-Create.
	ClassBoardClaim Class = "board-claim"
	// ClassPause is a pause that covers the run.
	ClassPause Class = "pause"
	// ClassAgentFailure is an agent launch that failed, a session that timed out, a failed fixer fork or a lost strand.
	ClassAgentFailure Class = "agent-failure"
	// ClassStaleBuild is a run driven by a build older than the newest one.
	ClassStaleBuild Class = "stale-build"
	// ClassReviewEscalation is a review escalation of cause hard-cap, circling, decision or stalemate.
	ClassReviewEscalation Class = "review-escalation"
	// ClassBudgetEscalation is a review escalation of cause budget.
	ClassBudgetEscalation Class = "budget-escalation"
	// ClassBounceBudget is a row's bounce budget exhausted.
	ClassBounceBudget Class = "bounce-budget"
	// ClassGateAttempts is a Stuck after a row's gate attempts ran out.
	ClassGateAttempts Class = "gate-attempts"
	// ClassRowDefect is a Webster failure, a run-exit audit finding, or a defect or hub config fault at a row.
	ClassRowDefect Class = "row-defect"
	// ClassLanding is a landing stop or a deploy failure at Land.
	ClassLanding Class = "landing"
	// ClassDriverNotParked is a verb refused because the run's driver has not parked; the verb waits instead.
	ClassDriverNotParked Class = "driver-not-parked"
	// ClassDeadDriver is a dead driver or an agent API error, reported by the dobby's notices rather than at a row.
	ClassDeadDriver Class = "dead-driver"
	// ClassRunQuestion is a stop the orch classifies:
	// an agent question, an entry overtaken, a scope change, a cancel,
	// or a gate failure only the run's parent settles.
	ClassRunQuestion Class = "run-question"
	// ClassOwnerHalt is a halt for the run's owner machine or a takeover.
	ClassOwnerHalt Class = "owner-halt"
	// ClassOperatorStep is a step only the operator can take, or a halt with no settling action open.
	// The orch classifies it, with one exception that the driver classes itself.
	// The exception is a start refused for want of the operator's approval.
	ClassOperatorStep Class = "operator-step"
	// ClassUnnamed is a stop no other class names, which the stop tackler takes first.
	ClassUnnamed Class = "unnamed"
)

// Level is a beam.autonomy level: which steps outside a run's own machinery go on without the operator.
// The action rows give each step's taker at each level.
// Its values are the strings the config holds, so a level read from config converts with Level(value).
type Level string

// The autonomy levels.
const (
	// LevelHalts gives the orch the everyday steps of a hub, such as a queue move or a config key.
	// It leaves the board's notes, drafts and other hub-wide steps to the operator.
	LevelHalts Level = "halts"
	// LevelFull gives the orch and the autonomy module every step a row does not keep for the operator.
	LevelFull Level = "full"
)

// Levels returns every autonomy level, in the order a toggle steps through them.
func Levels() []Level {
	return []Level{LevelHalts, LevelFull}
}

// RunsModule reports whether the autonomy module runs at reading: at the level full, read.
// A level that did not read answers every row's halts cell, so it runs no module.
func RunsModule(reading Reading) bool {
	return reading.Read && reading.Level == LevelFull
}

// Reach names the channel through which an instruction has the orch put an item to the operator.
// Its value names the stencil that words the channel, after the reach stencils' common prefix.
type Reach string

// The reaches.
const (
	// ReachBoardAndSlack puts the item on the board and on Slack, since the operator is not assumed present.
	// The board gets a user note per entry, and Slack one keyless knock-off line per instruction.
	ReachBoardAndSlack Reach = "board-and-slack"
	// ReachPane puts the item to the operator in the orch's pane, where the operator at the machine reads it.
	ReachPane Reach = "pane"
)

// OperatorReach answers the channel that puts an item to the operator at reading:
// the board and Slack at the level full, read, and the orch's pane otherwise.
// A level that did not read answers the pane, as every row's halts cell does.
func OperatorReach(reading Reading) Reach {
	if reading.Read && reading.Level == LevelFull {
		return ReachBoardAndSlack
	}
	return ReachPane
}

// ReadStampedLevel returns the level that stamp, read from a stored record, names, and reports whether it names one.
// Each level's name reads as itself.
// The names an earlier build stamped read as the level that now means the same:
// off, false and true as halts, and unattended as full.
// It serves stamped records alone, never a config layer, a run_settings value or a value `lym config` is told to set.
func ReadStampedLevel(stamp string) (Level, bool) {
	switch stamp {
	case string(LevelHalts), "off", "false", "true":
		return LevelHalts, true
	case string(LevelFull), "unattended":
		return LevelFull, true
	}
	return "", false
}

// Verdict names who settles a stop or takes an action.
// Its value is the stamp a halt records as its settler.
// Every site that asks a row gives a verdict one behaviour, whatever the row.
// An action row's cells hold operator, orch or module; lym is Settle's verdict alone.
type Verdict string

// The verdicts.
const (
	// VerdictLym has lym settle the stop alone, with no ask.
	VerdictLym Verdict = "lym"
	// VerdictOrch hands the stop or action to the orch alone, with a why.
	VerdictOrch Verdict = "orch"
	// VerdictOperator makes the stop a knock-off: it waits for the operator.
	// An action on it is taken only on the operator's word, the orch proposing or relaying,
	// and a verb run on it acts on that word.
	// At the level full it is no ask: the orch leaves the entry.
	VerdictOperator Verdict = "operator"
	// VerdictModule has the autonomy module take the action and mail the orch what needs the orch's judgement.
	VerdictModule Verdict = "module"
)

// BoundUnlimited is the bound of a class lym settles every time: a wait that ends on its own.
const BoundUnlimited = -1

// knockOffHaltAtRow is the halt count at a row from which a third-halt operator case holds.
const knockOffHaltAtRow = 3

// Decision is the settlement table's answer for one stop.
type Decision struct {
	// Verdict names who settles the stop.
	Verdict Verdict
	// Bound is how many settles of the class at the row the table grants lym: zero, a count or BoundUnlimited.
	Bound int
}

// operatorCase is when a class reaches the operator.
type operatorCase int

const (
	// operatorNever is a class whose operator column holds no counted case.
	operatorNever operatorCase = iota
	// operatorThirdHalt is a class that reaches the operator at the third halt at its row.
	operatorThirdHalt
	// operatorAlways is a class that always reaches the operator.
	operatorAlways
)

// settlement is one row of the settlement table.
type settlement struct {
	lymBound int
	operator operatorCase
}

// table is the settlement table, one row per class.
var table = map[Class]settlement{
	ClassBoardClaim:       {lymBound: 1, operator: operatorThirdHalt},
	ClassPause:            {lymBound: BoundUnlimited, operator: operatorNever},
	ClassAgentFailure:     {lymBound: 1, operator: operatorThirdHalt},
	ClassStaleBuild:       {lymBound: 0, operator: operatorThirdHalt},
	ClassReviewEscalation: {lymBound: 0, operator: operatorThirdHalt},
	ClassBudgetEscalation: {lymBound: 0, operator: operatorThirdHalt},
	ClassBounceBudget:     {lymBound: 1, operator: operatorThirdHalt},
	ClassGateAttempts:     {lymBound: 1, operator: operatorThirdHalt},
	ClassRowDefect:        {lymBound: 0, operator: operatorThirdHalt},
	ClassLanding:          {lymBound: 0, operator: operatorThirdHalt},
	ClassDriverNotParked:  {lymBound: BoundUnlimited, operator: operatorNever},
	ClassDeadDriver:       {lymBound: 0, operator: operatorNever},
	ClassRunQuestion:      {lymBound: 0, operator: operatorNever},
	ClassOwnerHalt:        {lymBound: 0, operator: operatorAlways},
	ClassOperatorStep:     {lymBound: 0, operator: operatorAlways},
	ClassUnnamed:          {lymBound: 0, operator: operatorThirdHalt},
}

// Known reports whether class has a row in the settlement table.
// A caller that reads a class from a stored record asks it, since another build may have written the record.
func Known(class Class) bool {
	_, known := table[class]
	return known
}

// Settle decides who settles a stop of class, from the row's halt count and lym's settles of the class there.
// It answers the operator when the class's operator case holds.
// Otherwise it answers lym while lymSettles is within the class's bound, and the orch after that.
// The answer is the same at every autonomy level.
// It panics on a class outside its constants, which only a caller's own bug produces.
func Settle(class Class, haltsAtRow, lymSettles int) Decision {
	row, ok := table[class]
	if !ok {
		panic(fmt.Sprintf("stopclass: unknown class %q", class))
	}
	decision := Decision{Verdict: VerdictOrch, Bound: row.lymBound}
	switch {
	case row.operator == operatorAlways || (row.operator == operatorThirdHalt && haltsAtRow >= knockOffHaltAtRow):
		decision.Verdict = VerdictOperator
	case row.lymBound == BoundUnlimited || lymSettles < row.lymBound:
		decision.Verdict = VerdictLym
	}
	return decision
}
