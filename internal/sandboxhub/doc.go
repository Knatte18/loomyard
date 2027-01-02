// Package sandboxhub decides what a run session of one hub may do on a hub of the machine it owns as a sandbox.
// It also runs what it admits, and decides which hubs a build that is no production build may write and bring up.
//
// # The permit
//
// A hub names the hubs it owns as sandboxes, by shortname, in its creel.sandbox_hubs,
// and its run sessions write the hubs listed there alone, never their own hub.
// Such a write is one a run session is otherwise refused there.
// These are writes of its hub-wide config, and of new tasks and a task's profile on its board.
// So are a release of a draft task, a change of a run status and a reopening of a done task or project there.
// They are also a pause, resume or revive of its runs, and the deferral of a run's drift baseline.
// The permit leaves a hub's creel.yaml refused, since its lists would let an owner run reach its own hub.
// A run session is a session whose strand name carries a task slug; its shortname names the hub it runs in.
// The deferral alone is also permitted to an orch of the owning hub, numbered or not, in the prime too.
// Every other session of the owning hub's prime stays refused.
// A shortname resolves per machine, so a sandbox hub is one beside the owning hub on the same machine.
// The hub written must be the one the machine record holds under its shortname, so another clone of a sandbox is not one.
// Like the refusals it lifts, the permit guards a mistaken write, not a determined agent:
// it reads the strand name the caller passes and nothing else about the session.
//
// # Dev builds
//
// A dev build writes the tracked hub-wide files and the instruction files of its sandboxes alone.
// It brings up no other hub.
// Its sandboxes are the hubs that creel.sandbox_hubs of the hub it was built in lists.
// As for a run session, the machine record must hold such a hub under its shortname.
// A throwaway hub under the harden sandbox root of the worktree it was built in is one too, with no list naming it.
// The hub it was built in is never one, also when it lists itself.
// A list that does not read lists no hub, and a dev build that does not say where it was made has no sandbox.
// A production build is never refused.
// [RefuseDevBuild] and [DevBuildLeaves] are the one place that decides this.
// A verb that brings a hub or a beam up refuses on the first.
// A write of config, stencils, specs or a marker is left out on the second, with one warning per hub and process.
//
// A build with no channel, as `go run` and a plain `go build` make it, counts as a dev build.
// It does not say where it was made, so no hub's list and no harden sandbox root gives it a sandbox.
// Its only sandboxes are the throwaway hubs of a test run: those under the directory the variable LYM_TEST_HUBS names.
// The test main of every test package sets the variable to the run's own temporary directory.
// It has to, since a test binary and the lym a test builds carry no channel either.
// A dev build takes no sandbox from the variable.
//
// # The verb table
//
// `lym sandbox <shortname> <verb path> [<slug>] [<payload>] [flags]` drives a sandbox through one row of a closed table.
// A row names a lym verb path, where it runs, whether it writes, the slug and payload it takes and the flags it admits.
// A request is typed: the target's shortname, the row, the slug, the payload and the declared flags' values.
// It never carries an argv, an environment, a directory or a key.
// A request is admitted only from a hub whose list names the target, never from the target itself:
// for a run session on every row, and for an orch on a row marked as one it sends, which `drift defer` alone is.
// An undeclared flag and a flag that names a file are refused.
// A slug is admitted only as the plain name of a task worktree that the sandbox's fabric lists on this machine.
// A config row with none of its print, resolved, set and unset flags is refused, so no editor opens.
//
// A config write is refused for the creel and env modules and for codex.home and codex.operator_home.
// It is refused for a value holding an environment marker.
// It is refused for a key whose longest covering category entry is not of the none category.
// It is refused for a key with an entry of another category under it.
// Every refusal names its way forward.
//
// # The runner
//
// An admitted row runs as a lym child on the host, in the sandbox's prime or in the task worktree its slug names.
// No caller text parses as a flag of the child,
// and a slug that only selects the worktree is never an argument of the child.
// The child's environment is a closed list of variables that locate the user's session and hold no secret.
// The strand name in it is the caller's, and no token of the host or variable a config marker could print reaches it.
// It has no standard input and no terminal, and its standard output and error are each cut at [OutputCap] with a mark.
// A write row whose child was stopped because the context ended may have written,
// so check with the row's read before a retry.
//
// The records row reads in process, with no child.
// It lists or prints the files of a sandbox task's records and logs.
// They lie under roots at the task's anchor in its records worktree, read through an [os.Root].
// The read refuses a path leaving its root and a root reached through a symbolic link.
package sandboxhub
