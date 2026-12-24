// Package arbiterstop decides which halted stops the arbiter may settle, by a rule per recipe.
//
// Eligibility holds both rules, and Check applies them to the status file, the stop envelope and the disk.
// HandsBack is the one predicate of a blocked stop that goes to the run's parent.
// HoldReading reads, off the task worktree, what an eligible-stop hold decides on.
// ExtraRoundOpen says whether the segment's one extra round past the hard cap is open for the arbiter to grant.
// RuleBudget says whether a `budget` escalation leaves the accept and the segment's one continue open;
// a grant opens the continue at the round it was recorded at.
// Both decide from the facts of the escalated round, the same at every autonomy level.
//
// Under the loom rule, a fixer's escalate halt is neither a landing halt nor a decision halt,
// so it is eligible as a blocked stop.
// A stop that reaches the arbiter as a tackler's hand-back meets the same rules.
// Readers.Batten, set by NewBattenReaders, selects batten's rule instead:
// a stop the tackler escalated is eligible, error stops of any kind and blocked stops included.
// A hand-back to the run's parent is the exception:
// a spent bounce budget, an unmet precondition and a blocked Land stop that honours a pause.
// Batten has no landing halt, so no batten stop is refused as one.
// A loom refusal ends with HandBackWayForward, and a batten refusal with BattenHandBackWayForward.
//
// Do not move this package into the loom CLI package: batten must call it,
// and the batten CLI cannot import the loom CLI without linking tree-sitter into its test binary.
package arbiterstop
