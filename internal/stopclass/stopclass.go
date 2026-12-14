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
	// The exception is a review escalation at full autonomy that no accept or continue passes.
	ClassOperatorStep Class = "operator-step"
	// ClassUnnamed is a stop no other class names, which the stop tackler takes first.
	ClassUnnamed Class = "unnamed"
)

// Level is a beam.autonomy level: how far the orch settles a run's halts without the operator.
// Its values are the strings the config holds, so a level read from config converts with Level(value).
type Level string

// The autonomy levels.
const (
	// LevelOff relays to the operator every halt the orch does not settle.
	LevelOff Level = "off"
	// LevelHalts has the orch settle every halt but the knock-offs.
	LevelHalts Level = "halts"
	// LevelFull has the orch settle every halt and never ask the operator; only a knock-off reaches them.
	LevelFull Level = "full"
)

// Levels returns every autonomy level, in the order a toggle steps through them.
func Levels() []Level {
	return []Level{LevelOff, LevelHalts, LevelFull}
}

// ReadStampedLevel returns the level that stamp, read from a stored record, names, and reports whether it names one.
// Each level's name reads as itself.
// The names an earlier build stamped read as the level that now means the same:
// false as off, true as halts and unattended as full.
// It serves stamped records alone, never a config layer, a run_settings value or a value `lym config` is told to set.
func ReadStampedLevel(stamp string) (Level, bool) {
	switch stamp {
	case string(LevelOff), "false":
		return LevelOff, true
	case string(LevelHalts), "true":
		return LevelHalts, true
	case string(LevelFull), "unattended":
		return LevelFull, true
	}
	return "", false
}

// Verdict names who settles a stop or takes an action.
// Its value is the stamp a halt records as its settler.
// Every site that asks a row gives a verdict one behaviour, whatever the row.
type Verdict string

// The verdicts.
const (
	// VerdictLym has lym settle the stop or take the action alone, with no ask.
	VerdictLym Verdict = "lym"
	// VerdictOrch hands the stop or action to the orch alone, with a why.
	VerdictOrch Verdict = "orch"
	// VerdictOperator makes the stop a knock-off: it waits for the operator.
	// An action on it is taken only on the operator's word, the orch proposing or relaying,
	// and a verb run on it acts on that word.
	// At the level full it is no ask: the orch holds the run or leaves the entry.
	VerdictOperator Verdict = "operator"
	// VerdictHeld has nobody take the action: a verb run on it refuses,
	// and the orch holds the run and posts its `[operator]` held line, which brings the operator to it.
	VerdictHeld Verdict = "held"
	// VerdictSetting leaves the action to the layered config key the row names, as the key decides.
	VerdictSetting Verdict = "setting"
	// VerdictNone has nobody take the action at that level.
	VerdictNone Verdict = "none"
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

// operatorCase is when a class reaches the operator under the levels "halts" and "full".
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

// Settle decides who settles a stop of class at level, from the row's halt count and lym's settles of the class there.
// It answers the operator when the level is "halts" or "full" and the class's operator case holds.
// Otherwise it answers lym while lymSettles is within the class's bound, and the orch after that.
// It panics on a class or level outside its constants, which only a caller's own bug produces.
func Settle(class Class, level Level, haltsAtRow, lymSettles int) Decision {
	row, ok := table[class]
	if !ok {
		panic(fmt.Sprintf("stopclass: unknown class %q", class))
	}
	decision := Decision{Verdict: VerdictOrch, Bound: row.lymBound}
	switch level {
	case LevelOff:
	case LevelHalts, LevelFull:
		if row.operator == operatorAlways || (row.operator == operatorThirdHalt && haltsAtRow >= knockOffHaltAtRow) {
			decision.Verdict = VerdictOperator
			return decision
		}
	default:
		panic(fmt.Sprintf("stopclass: unknown level %q", level))
	}
	if row.lymBound == BoundUnlimited || lymSettles < row.lymBound {
		decision.Verdict = VerdictLym
	}
	return decision
}
