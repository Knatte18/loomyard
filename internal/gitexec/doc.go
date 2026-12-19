// Package gitexec runs git as a subprocess and reports the outcome in one of two shapes.
// Run is the checked default: a non-zero git exit is a failure, returned as *GitError.
// RunStdin is the second checked form, feeding a stdin text to git.
// RunGit is the raw form, for the sites where a non-zero exit is an answer rather than a failure.
// An exec-level failure, git not being runnable at all, is returned unwrapped.
// So errors.As on *GitError means "git ran and rejected this".
// A git below lym's minimum version returns a floor error, the other non-*GitError result.
//
// # Floor
//
// The version is checked once per process before the first command,
// and a parsed version below the floor refuses every call.
// Bound: a long-lived daemon keeps its cached answer after a git upgrade during its life.
//
// # Remote bounds
//
// A remote subcommand (push, fetch, pull, clone, ls-remote) runs in its own process group under a ten-minute deadline,
// with git's HTTP low-speed limit set to 1000 B/s for 60 s.
// At the deadline the call kills the whole process group on Unix and git alone on Windows.
// It returns a *GitError whose Timeout is the deadline and whose exit code is -1.
// IsTransportFailure reports such a timeout, and a transfer the low-speed limit stopped, as a transport failure.
// It reports a remote whose repository path is gone from this machine as one too.
// A removed origin directory, or one below an unmounted mount point, then reads as a refused connection does.
// Bound: a mount point left as an empty directory reads as a refusal.
// A local subcommand runs unbounded.
// A remote subcommand waits through the network gate while a pause is on, after any host wait.
// The gate is the one a context-taking runner's context carries, else the process's installed gate.
// That wait counts against no deadline.
// The bounds are not configuration.
//
// # Stall bound
//
// The low-speed limit never covers the connection's setup, so a remote that never answers is bounded separately.
// A remote call whose remote has sent no packet 30 s in is killed and run once more.
// Such a call changed nothing on the remote, so the retry is safe for a push.
// A second stall returns a *GitError whose Stalled is set, which IsTransportFailure also reports.
// Bound: a connection that stalls after the first answer is held by the low-speed limit and the deadline alone.
// An operator's own GIT_TRACE_PACKET is overridden for a remote subcommand.
// Under tenter's freeze verb the 30 s run from git's own start, so the verb's holds do not count against them.
// git reports that start through a GIT_TRACE file, which overrides an operator's own GIT_TRACE there.
//
// # Host wait
//
// A remote subcommand to a network host waits out the machine's wait on that host before it passes a pause's gate.
// A call asleep in the wait is therefore not marked in flight.
// A call that a pause held drops its mark and reads the wait again once the pause lifts, before it is marked again.
// Every wait of one call counts against the one limit.
// SetHostWaitLimit bounds that wait for a process an agent blocks on:
// a call whose wait would end past the bound runs no git and returns a *GitError that IsTransportFailure reads as owed.
// A process that installs no limit waits at most the longest host wait in all.
// While a HoldHostWaitsUnslept hold stands, as it does under the remote-refs lock, the bound is zero.
// Before each sleep and before a refusal the call probes the host with one short ls-remote.
// A host that answers ends the wait for the whole machine,
// so a call sleeps at most one probe interval after the network returns.
// AwaitRemoteHost waits out a remote's host wait with no other call, for a caller about to take a lock.
// A failure to reach the host, as IsTransportFailure reads it, starts or lengthens that wait for the whole machine.
// A success clears the wait, and a refusal from a host that answered leaves it as it stands.
// The host is the one the command's repository argument names; a remote name is read as its configured URL.
// A command that names no repository reaches origin's host.
// A local path and a loopback host cross no network and never wait.
//
// # Environment
//
// Every git child drops GIT_DIR and GIT_WORK_TREE so it follows the directory it is run in.
// One command therefore never reads one repository and writes another.
// Bound: an operator who sets either variable to point `lym` at another repository has it ignored.
// Every git child runs with GIT_OPTIONAL_LOCKS=0,
// so a read-only command never takes the index lock and fails a concurrent `git add`.
// Bound: a read probe leaves the stat cache unrefreshed.
//
// # Repository config
//
// A `git config` call, a config listing git makes for the overrides and the `--version` probe start unconfined.
// So do the `git var` that names the system config file and a read of a remote's URL by `remote get-url`;
// none of the five runs a hook or a program the config names.
// Each of them, like every unwrapped spawn of the package, starts the git RealGit resolves.
// Every other git child starts with core.hooksPath set to lym's own hooks directory.
// It also starts with core.fsmonitor off and safe.bareRepository set to explicit.
// It starts with submodule.recurse off and diff.ignoreSubmodules set to all too.
// So git takes a bare repository only when the call names it with --git-dir.
// It never takes one it finds from the directory it runs in.
// A command that would recurse into a submodule stays out of it, and a status or diff reports no change inside one.
// Bound: an add and the diff plumbing still enter a gitlink whatever those keys say.
// A filter driver a nested repository's own config defines, picked by a `.gitattributes` there, still runs.
// A `.git` file's gitdir line still sends git to whatever directory it names.
// The hooks directory sits under the per-user lym state directory, outside every worktree.
// It holds lym's post-checkout hook alone.
// A diff, log, show or blame runs with no external diff program and no textconv filter.
// Each program-running key a repository scope sets is overridden with -c:
// the ssh command, every signing program, every filter and merge driver, and the credential helpers.
// A repository scope is the local or worktree config, or a file either includes.
// An overridden key takes the operator's own value from the system, global or command scope.
// Without one it takes a value that runs no program of the repository's:
// git's default ssh or signing program, an empty filter command, a merge driver that merges as git's text driver does.
// A filter's required setting is not overridden,
// so a required filter left with no command fails the call instead of passing content through unfiltered.
// Every checkout of a path such a filter covers fails, as every add of one does.
// A repository filter process fails the call when the operator sets the same filter's clean or smudge but no process:
// git runs no clean or smudge of a filter whose process is set, even to an empty value.
// A repository credential helper empties the helper list, which then gets back the operator's helpers in order.
// A `.gitattributes` names a filter or merge driver only by name, so it reaches no program the repository defines.
// A key no -c can name, one holding "=", fails the call.
// Bound: an included file is read, as git reads it, and its program-running keys are overridden all the same.
// Bound: a key outside these is not overridden.
// A remote's upload-pack program and a URL rewrite to the ext transport are two such keys.
//
// # Config read
//
// The config is read in process, as `git config --list` lists it.
// It is kept per directory until a file it depends on changes.
// The read follows includes, the gitdir and onbranch conditions of an includeIf, and a worktree's own config.
// A config file's parse is kept for one read, so a file reached through two includes is parsed once.
// The system config file's place comes from the environment, or else from one `git var` per process.
// git lists the config instead wherever its answer could differ from the read:
// under an environment variable that adds config or changes how git finds a repository;
// and for a hasconfig condition, a file git refuses or a repository format the read does not know.
// RepositoryConfig returns the config's entries of every scope in the order git lists them.
// It fails where the read cannot follow the global options a call names its repository with.
// RemoteURL reads a remote's URL from the same config, as `git remote get-url` prints it.
// It runs that command for a name no config entry configures, a remote with no URL, or a URL rewrite git refuses.
// ConfiguredRemoteURL is the in-process half alone: it starts no git.
// It fails with ErrRemoteURLNeedsGit where RemoteURL runs git.
// It fails so too while only git has named the system config file, which RemoteURL asks once.
// A caller with its own runner asks git through that runner.
// Bound: a key git refuses only where a command reads it, such as a core key written with no value, fails no read.
// Bound: git's check of a repository's owner, and its stop at a mount point, are not followed.
// A repository either would make git refuse or miss is read.
// Bound: a file rewritten in place within one tick of the file system's clock, at its old size, keeps the kept answer.
// Bound: under git's own listing, a global config file created after a read is missed.
// It is read once a file the read depends on changes.
//
// # Wrapped runs
//
// A Runner runs many local git commands through one start of a program its caller's Wrap answers, such as a confinement.
// That program runs a POSIX shell, and the wrapper's variables are added to the shell's environment.
// The shell runs each git it is handed, with git's whole argument list, so lym's hooks directory and overrides reach git.
// It takes each command through files in a spool directory, and answers its exit status on a pipe.
// Each request and answer line carries a secret of that shell's start, against a line forged by a git's child.
// The secret holds while the kernel refuses that child the shell's memory.
// Yama's ptrace_scope of 1 or more refuses it.
// It also takes a PID namespace of the wrapper's own, in which the shell ends the child before the next request.
// A remote subcommand is refused there.
// Tenter's freeze verb goes around the wrapper, since tenter refuses a hold from inside a confinement,
// and the verb hands the wrapper its own environment.
// Under the verb, the wrapper's own refusal with the verb's refusal status reads as the verb's.
// Each git gets the extra variables that the Runner's filter keeps, such as those a start of the wrapper would pass on.
// The freeze verb goes around that one start, so it holds a matching start for as long as the shell runs.
// A shell started outside the verb is replaced by one under it at the first run after a start registers.
// Inside a PID namespace of the wrapper's own, the shell ends every process a git left once that git has ended.
// StopReflogs makes every git child, wrapped or not, create no reflog while it is on.
//
// # Tented starts
//
// A tenter start whose policy holds a `git_check` section registers in tenter's directory under the runtime directory.
// While a registration file stands there, every git child runs under `lym tenter freeze`.
// The exceptions are a config listing, the `git var` call, the `--version` probe and a read of a remote's URL.
// None of them runs a hook or a program a repository's config names,
// and a key planted after the listing is still met by the frozen git's check.
// The verb freezes and checks each start that can write what git reads in the call's directory, runs git, then thaws it.
// So no git of lym's meets a hook or config key a tented program wrote after its start's last check.
// A refusal of the verb runs no git and returns a *FreezeRefusedError, which is not a *GitError.
// It refuses while the start holds a git lock, and when its hold of at most 10 s times out.
// It also refuses while a matching start is orphaned or unsettled, or its registration lock stays held,
// and its line names the way forward.
// A process inside a tent runs the real git itself: its git is confined with it, and tenter refuses a hold from a tent.
// The real git is the first git on PATH that is no git shim.
// Every unwrapped spawn of the package resolves it through RealGit, so none of them reaches the shim.
// Off Linux, and under go test, git runs itself too.
// So does every git of a process that called SkipFreeze, one that runs git only on trees no start can write.
// The check reads the call's directory alone, not a --git-dir the call names.
// Bound: a start that registers while git runs is not frozen for that git.
//
// # Start retry
//
// A git start refused for EAGAIN is retried a few times.
// git never ran on such a failure, so the retry repeats no side effect.
// Under tenter's freeze verb the refusal is read from the verb's exit status and line, and retried the same way.
// A start still refused after the last try returns its exec error unwrapped, or under the verb one that wraps EAGAIN.
//
// # Limits
//
// On Windows there is no process group to signal, so a timed-out git's helper process may outlive the kill.
// The wait on the command's output pipes is bounded separately, so such a helper cannot hang the call.
//
// # Kill outcome
//
// A kill's outcome reaches the logs through SetKillReporter, which cannot change the kill or the call's result.
package gitexec
