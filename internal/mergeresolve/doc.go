// Package mergeresolve merges a source branch into the current pair.
// On a conflict it resolves the merge in a fresh, higher-capability LLM session with a clean context,
// and it never switches `/model` inside a polluted session.
// A caller that accepts only conflict-free merges sets `Deps.RefuseConflicts`,
// and a conflicting merge then aborts and reports stuck, with no session.
//
// A conflict counts as resolved only when no conflict marker remains in the conflicted paths;
// the session's own claim of success never decides.
// A session hands back a conflict whose sides ask for different results by naming both in its report.
// `Resolve` then aborts the merge with no retry, and `Result.HandedBack` tells that stuck verdict from the others.
// Staging and concluding a merge cannot be undone,
// so every exit before the merge concludes aborts it and reports stuck.
// A scan still dirty after the last retry aborts the merge and reports stuck instead of concluding it.
//
// `Resolve` takes the source branch and a tip.
// An empty tip merges the source branch by name.
// A set tip merges exactly that commit as a merge-in of the source branch, whatever the branch has moved to since.
//
// An edit the session makes to a tracked file outside the conflicted paths lands in the merge commit.
// Such an edit keeps the merged tree building.
// A new file never lands there.
// When the session leaves an untracked file, `Resolve` aborts the merge before staging anything,
// and reports stuck, naming every untracked file.
//
// A resolution report holds the diagnostics of one call only.
// `Resolve` removes, when it starts, every report an earlier call left in the scratch directory.
//
// `Resolve` never touches merge state a human left behind.
// When a foreign merge is already in progress, `Resolve` reports stuck with that cause.
//
// It takes every path it operates on as an absolute argument and derives none of its own.
//
// The package describes one repository throughout,
// so none of its identifiers, string literals or comments may name either fabric-internal side.
// An AST test over every identifier enforces that ban.
package mergeresolve
