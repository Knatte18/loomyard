// Package gitshim is the git that lym puts first on PATH inside a tented session.
// It reads each call and passes, forwards or refuses it.
// A passed call replaces the process with the real git, so it costs no git process beyond the one it runs.
// A forwarded call is a typed operation on the session's worktree, which the broker judges and runs outside the tent.
// A refused call names a way forward.
//
// A forwarded commit runs the repository's pre-commit, prepare-commit-msg and commit-msg hooks inside the tent.
// The host that writes the commit runs none.
// The other hooks cannot stop a commit and do not run.
// commit -a forwards its stage before the hooks, so they see the index the commit writes,
// and a hook failure after it leaves that stage in the index.
// Before that stage, commit -a refuses an unfinished git operation and a detached HEAD.
// It also stops there on a message it cannot read or that is empty.
//
// The shim is a convenience, never the boundary.
// A session that calls the real git by its path, clears PATH or starts a process with its own PATH skips it,
// and the session's filesystem grants then refuse every write to the code store.
// The list of refused forms is likewise a message aid: a write it misses fails on those grants with git's own error.
// The shell guard's amend row refuses --amend in the agent's shell,
// and the shim refuses it for programs that guard does not see.
//
// Measured on the machine Neve on 2026-12-14, each the median of 20 runs:
// a passed git rev-parse HEAD took 14 ms through the shim and 1 ms with the real git,
// and a git commit -m of one changed file took 201 ms through the broker and 5 ms with the real git.
// The host's part of such a commit was measured on Neve on 2026-12-17, under a real tenter on a test hub.
// Its median of 20 runs fell from 394 ms to 140 ms.
// The setup differs from the one above, so these two figures do not compare with the 201 ms.
// The host now starts tenter once in place of three times, and that one start is nearly all of what is left.
package gitshim
