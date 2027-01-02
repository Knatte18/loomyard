// Package dotgit reads a directory's `.git` entry, a repository's worktree list and the config git sees, in-process.
// It yields the git dir, the common dir, whether they form a usable repository, the worktree root above a path,
// and the worktrees `git worktree list --porcelain` reports.
// The main worktree's root and whether the refs are kept as files each have a read of their own, which lists none.
// It names the paths of a repository's git data whose content makes git run a program:
// its config, worktree config and hooks.
// It tells when a `.git` file names a git dir outside a given folder, as after a move of that folder.
// It is the one `.git` parser and imports the standard library alone.
//
// It is a separate package because `lymcwd` uses it and cannot import `gitrepo`.
// `gitrepo` reaches `lymcwd` through `logger`.
//
// ListWorktrees matches `git worktree list --porcelain` from git 2.43 on.
// ListConfig lists the config as `git config --list --show-scope` lists it.
// An error wrapping ErrRefStorage or ErrConfigUnsupported means only git can give the answer.
package dotgit
