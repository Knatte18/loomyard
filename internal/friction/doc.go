// Package friction composes the Tier 2 friction-note directive for an agent's prompt.
// It also composes the non-clobbering path the agent writes its optional note to.
// It copies a run's notes on to another directory too.
//
// The package is a leaf, free of feature imports: the Friction Leaf Invariant's allowlist bounds what it imports.
//
// # Why agents write notes
//
// An agent that files an issue only when it decides to misses the run that never reaches that reflective moment.
// Tier 2 asks every code-touching or interviewing agent to jot a short note whenever something felt like friction.
// It asks for this throughout the run rather than only at the end.
// A later reflection pass then has raw material even when the agent never finished.
//
// # Why "off" is an empty path, not a boolean
//
// The resolved value is the composed note path, and empty means Tier 2 is off.
// Directive returns ("", nil) for an empty note path.
// NotePath returns "" for an empty friction directory.
// There is no separate enabled flag a resolved path could contradict.
//
// # Go-authored notes
//
// Besides the agent-written notes, there are Go-authored notes, written under paths from NotePath.
// One is written when a run halts or is resumed after a crash.
// A note handed on to a reflection is not deleted before the reflection has covered it.
//
// # Note copies
//
// CopyNotes copies a directory's notes into another directory, and is the one writer of such copies.
// A reader of the destination must skip a name that IsCopyTempName recognises:
// an interrupted copy may leave it partial.
// CopyNotes takes no lock: a lock over the destination is its callers' to hold.
//
// # Why three roles
//
// Role selects one directive-text variant per agent shape, because each shape needs its own wording:
// RoleImplementer for any agent editing code;
// RoleReviewFix for the review fixer;
// and RoleInterview for the interview agent, whose job is neither editing nor reviewing.
//
// # Missing marker
//
// WarnIfMarkerAbsent warns about a stencil that lacks the directive marker,
// since a computed directive would otherwise be dropped with no signal anywhere.
package friction
