// Package arbiterstop decides which halted stops the arbiter may settle.
//
// Eligibility holds the rule, and Check feeds it from the status file, the stop envelope and the disk.
// Every verb and hold that judges a stop answers through them, so the answers cannot disagree.
//
// The package also reads what batten's eligible-stop hold decides on:
// HoldReading returns the task worktree's arbiter facts as a battenshed.ChildArbiterStop.
//
// It is not in the loom CLI package because batten must call it,
// and the batten CLI cannot import the loom CLI without linking tree-sitter into its test binary.
//
// An awaiting stop is eligible only with a pending review escalation.
// The cause must be `hard-cap`, `circling`, `decision`, `stalemate` or `budget`.
// An unknown cause and an unreadable record go to the run's parent.
// An escalation the Bouncer recorded as the operator's alone goes to the operator, read through AwaitsOperator.
// ExtraRoundOpen narrows that reading.
// Where it leaves the segment's one extra round past the hard cap open, the arbiter judges whether to grant it.
// RuleBudget then opens the continue at the round the grant was recorded at.
// RuleBudget holds the arbiter's rules for a `budget` escalation.
// It says whether the accept and the segment's one continue are open.
// It decides from the run's autonomy level and the facts shedadapters reads off the escalated round.
// The accept it leaves open is the one the settlement table gives lym at that level, and no level is compared here.
// The judged Stop carries that level, which the arbiter's prompt names.
// RoundHeld reads whether an escalated round leaves the run's parent no accept and no continue.
// It reads at the run's level and its cell overrides.
// lym then holds the run: a round over an unread input, or a spent budget with a BLOCKING finding open or a red gate.
// A blocked stop that is a landing halt or a decision halt is refused too, since only the run's parent lifts it.
// HandsBack is the one predicate of a blocked stop that goes to the run's parent.
// A fixer's escalate halt is neither, so it is eligible as a blocked stop.
// A tackler's hand-back is eligible only where the settlement table gives lym that call at the run's level.
// An admitted hand-back then meets the rules above.
// Every refusal ends with HandBackWayForward.
//
// The rule is per recipe.
// Readers.Batten, set by NewBattenReaders, selects batten's rule:
// a stop the tackler escalated is eligible, error stops of any kind and blocked stops included.
// A hand-back to the run's parent is the exception:
// a spent bounce budget, an unmet precondition and a blocked Land stop that honours a pause.
// Each is refused with a refusal ending in BattenHandBackWayForward.
// Batten has no landing halt, so no batten stop is refused as one.
// Every other reader set answers by the loom rule above.
package arbiterstop
