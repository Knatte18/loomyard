// Package mergeresolve merges a source branch into the current pair.
// On a conflict it resolves the merge in a fresh, higher-capability LLM session with a clean context,
// and it never switches `/model` inside a polluted session.
// A caller that accepts only conflict-free merges sets `Deps.RefuseConflicts`,
// and a conflicting merge then aborts and reports stuck, with no session.
//
// A conflict counts as resolved only when no conflict marker remains in the conflicted paths;
// for a path that held marker lines, the session's own claim of success never decides.
// Git leaves no marker in a binary file both sides changed, nor in a file one side deleted and the other changed.
// `Resolve` notes such paths before the first session and names them in the prompt,
// and each stays unresolved until a session's report states what it chose for it.
// That the file is unchanged or gone proves nothing, since either can be the right resolution or one nobody made.
// A choice the worktree contradicts settles nothing: deleted for a path that exists, or edited for an absent one.
// A retry is told only the paths still unresolved.
// A session hands back a conflict it cannot settle by naming it in its report.
// Such a conflict has sides that ask for different results.
// Or the session cannot find out what the other side did, or the result needs content the worktree lacks.
// `Resolve` then aborts the merge with no retry, and `Result.HandedBack` tells that stuck verdict from the others.
// Staging and concluding a merge cannot be undone,
// so every exit before the merge concludes aborts it and reports stuck.
// A path still unresolved after the last retry aborts the merge and reports stuck instead of concluding it.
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
