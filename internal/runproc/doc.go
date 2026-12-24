// Package runproc owns the owner record of a run's processes and the one sequence that ends them.
//
// Every detached or long-lived process lym starts for a run registers a Record under its owner:
// the run's slug, or HubOwner for the hub's own processes.
// A record holds the pid, the process group when the process leads it, and the start time.
// It also holds the role, the command line and the registration time.
// The role is one of the `Role` constants.
// The hub's own processes register under `HubOwner`.
// Their roles are `RoleSync` and `RoleSlackRelay`.
// `RoleBoardServer` is the role the board server of an older lym registered; a record of one is still ended and pruned.
// `RoleFarmListener` and `RoleFarmStarter` are theirs too, and so is `RoleActionRunner`.
// `RoleViewAction` marks a `lym` verb the hub view runs as the operator's child.
// Its owner is that of the run the verb acts on, or `HubOwner` for a verb in the prime.
// A fixer strand role that `internal/gatefixer` declares is also valid; its `Registrar` registers it.
// The provider process of a worktree's orch session registers through `RegisterOrch` as `RoleOrch`.
// Its owner is the beam's slug, or `HubOwner` for the prime.
// The orch's start registers it, not the process itself, so the record reads the process's group from the process table.
// `InProcessRecord` builds the record of work a process runs for an owner inside itself, such as a dobby's batten pass.
// The record carries InProcess, its host's pid and no group.
// No end signals it or a process below it, and its pid is spared in that owner's end, so an end never reaches its host.
// `IsRegistered` reports whether a live record names a pid under a role.
// Register writes `<dir>/<owner>/<pid>-<start time>.json` through `internal/state`,
// so a key the record does not declare survives a rewrite by an older binary.
// The package is told its directory and derives no path.
// `HubOwner` is the Bolt checkout's directory name, which the fabric slug check refuses as reserved hub geometry,
// so no slug can take it.
//
// No process removes its own record, bar the host of an in-process record, which removes it once the work ends.
// The process that waited on a registered child may remove the child's record through `Remove` once the child ended.
// List prunes on read:
// it drops every record whose pid is gone or carries another start time, together with its lock file;
// it skips a file that does not decode.
// A zombie has ended and only waits for its parent's wait.
// List leaves its record out of the result but keeps the file until the zombie is reaped;
// members of the zombie leader's group may still run, and End still reaches them through the kept record.
// Where no start time can be read, as on Windows, a record with an empty start time lives while its pid runs.
// Owners lists every owner directory the same way.
//
// End, EndSparing, EndRole, SuspendRole, EndRecord, EndSubject and QuitRecord alone signal a registered process.
// End is the base sequence.
// For an owner's live records, leaving out the caller and its ancestors, End reads every process once.
// Before its first signal it writes an EndNotice for each record it ends and each process below one.
// The notice file is `<pid>-<start time>.end`.
// It then sends SIGTERM to each recorded leader's group and each recorded non-leader by pid.
// It sends SIGTERM to every process below a record too.
// It waits up to `endGrace` for the signalled processes to disappear, then sends SIGKILL to what is left.
// Every signal follows a comparison with the last reading:
// a pid is signalled only while its start time matches;
// a group only while a live process still reports it with a start time at or after the recorded one.
// A pid that is a zombie, absent or carries another start time counts as gone.
// End re-lists the owner up to `endPasses` times, so a process registered during the end is reached.
// It returns each process it ended and, for processes that survive SIGKILL, a SurvivorsError that names them.
// A notice is written under the ended owner, and under every other owner whose live record names the same process.
// It names the caller's pid and command line and the time.
// A process that catches the signal reads its own notice through `ReadOwnEndNotice`, so it can name its sender;
// a signal with no notice came from outside lym's ends.
// List prunes a notice with its record, and Remove removes it.
// The end itself removes a notice of a process with no record under the ended owner once that process is gone.
// EndSparing is End with named roles left alone, the processes below them included.
// The session end that is not a teardown uses it to spare `RoleDobby`.
// EndRole is End for one role.
// It ends only the live records of that role under the owner, and the processes below them.
// It leaves every other record and the processes below it alone.
// SuspendRole is EndRole whose notices carry Resumes,
// so a run whose loop it ends is resumed by the run's next driver instead of left halted.
// The stop of a beam's dobby uses it.
// EndRecord is End for one record.
// It ends only the live record of that pid under the owner, and the processes below it.
// It leaves every other record, of the same role too, and the processes below them alone.
// EndSubject ends every process this machine runs for a subject another machine owns.
// It ends each of the subject's runs, then the subject's own records but its dobby.
// The dobby is ended last, and only when the caller asks.
// It leaves every teardown child alone.
// In the subject's own pass it also leaves alone what serves the whole hub:
// the board syncs, the detached pushes, the Slack relay and the farm listener.
// The runner of an action's script is left alone there as well.
// QuitRecord sends SIGQUIT to one live record under an owner, that process alone.
// It waits up to `endGrace` for the process to exit.
// Once it has exited, QuitRecord runs the caller's exit hook and then ends the group and the processes below it.
// A Go program prints its goroutine stacks to its standard error on SIGQUIT,
// so a caller that ends a stalled process captures where it was blocked by a QuitRecord before its EndRecord.
// EndProcess runs the same sequence on one unregistered pid.
// It serves the orphans `lym tender reap` ends and those the Hardener sandbox reaper ends under a sandbox root.
//
// On Windows no start time can be read and no group can be signalled.
// End, EndSparing, EndRole, SuspendRole, EndRecord, EndSubject, QuitRecord and EndProcess therefore signal nothing.
//
// The package imports only the standard library and these internal packages:
// `internal/proc`, `internal/state`, `internal/logger` and `internal/lymcwd`.
package runproc
