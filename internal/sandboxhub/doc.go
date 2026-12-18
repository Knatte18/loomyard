// Package sandboxhub decides what a run session of one hub may do on a hub of the machine it owns as a sandbox.
// It also runs what it admits.
//
// # The permit
//
// A hub names the hubs it owns as sandboxes, by shortname, in its creel.sandbox_hubs,
// and its run sessions write the hubs listed there alone, never their own hub.
// Such a write is one a run session is otherwise refused there.
// These are writes of its hub-wide config, and of new tasks and a task's profile on its board.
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
// # The verb table
//
// `lym sandbox <shortname> <verb path> [<slug>] [<payload>] [flags]` drives a sandbox through one row of a closed table.
// A row names a lym verb path, where it runs, whether it writes, the slug and payload it takes and the flags it admits.
// A request is typed: the target's shortname, the row, the slug, the payload and the declared flags' values.
// It never carries an argv, an environment, a directory or a key.
// The judge admits a request only from a hub whose list names the target, never from the target itself:
// for a run session on every row, and for an orch on a row marked as one it sends, which `drift defer` alone is.
// It refuses an undeclared flag and a flag that names a file.
// It admits a slug only as the plain name of a task worktree that the sandbox's fabric lists on this machine.
// A config row with none of its print, resolved, set and unset flags is refused, so no editor opens.
//
// A write row is admitted only while the tenting of the sandbox's prime is on.
// The one write admitted otherwise turns that tenting on.
// A config write is refused for the creel and env modules and for codex.home and codex.operator_home.
// It is refused for a value holding an environment marker.
// It is refused for a key whose longest covering category entry is not CategoryNone.
// It is refused for a key with an entry of another category under it.
// A confinement key is admitted only set to its most confining value: on, above any partial state, above off.
// Every refusal names its way forward.
//
// # The runner
//
// An admitted row runs as a lym child on the host, in the sandbox's prime or in the task worktree its slug names.
// The child's argv is the row's verb path and declared flags, then `--`, then the row's positionals.
// So no caller text parses as a flag, and a slug that only selects the worktree never enters the argv.
// Its environment is a closed list of variables that locate the user's session and hold no secret.
// The strand name in it is the caller's, and no token of the host or variable a config marker could print reaches it.
// It has no standard input and no terminal, and its standard output and error are each cut at [OutputCap] with a mark.
// The runner waits for the child's end.
// When its context ends first, the child gets SIGTERM, is killed after a grace period, and is waited on.
// The runner then answers an error instead of the child's status.
// For a write row it says to check with the row's read before a retry.
// The creel daemon that runs a row for a tented caller ends that context at its stop.
//
// A tented session sends its request through the strand broker, which places the caller by its pane's identity record.
// There the caller's strand name is the placed one, so the permit is a boundary, not only a guard.
//
// The records row reads in process, with no child.
// It lists or prints the files of a sandbox task's records and logs.
// They lie under four roots at the task's anchor in its records worktree, read through an [os.Root].
// The read refuses a path leaving its root and a root reached through a symbolic link.
package sandboxhub
