// Package gaterun is the machinery of one tier attempt that `lym gate test` and the farm server share.
// It runs the shell of a tier or of the build as a child tied to the running process.
// It also runs other commands of a run at low CPU priority.
// It builds the prebuilt `lym` and checks an attempt for stray files.
//
// # Prebuilt lym
//
// PrebuildLym builds `cmd/lym` from the worktree root it is told, at low CPU priority.
// Its go runs set `GOTOOLCHAIN=local` and append `-mod=readonly` to GOFLAGS,
// so the worktree's go.mod picks no other Go release and no run rewrites go.mod or go.sum.
// With a store directory it keeps the binary there under a name from its content hash.
// Two builds of an unchanged tree then give one path, so go test keeps a re-run cached.
// Told the VCS stamp the build carries, the store also indexes the binary by a key of the build's source.
// The key hashes the stamp, the build flags, the `go env` the build sees and each module's go.mod.
// It also hashes every file the build compiles or embeds outside the standard library, which `go list -deps` names.
// A later build of a source key the store indexes runs no `go build`, which spares its link on an unchanged tree.
// A key that cannot be read, such as one whose `go list` fails, leaves the build to run.
// It prunes the entries whose last use is long past, logging each.
// A run holds the stored binary it uses through a shared lock on a hold file beside it,
// and a prune spares every entry a live run holds, so a suspended host that makes a held binary look old loses none.
// RemoveUnheldPrebuilt gives any other cleaner of a store the same rule for one entry.
// A lock beside the store directory keeps a removal from running while a hold is being taken.
// Bound: an input the key does not read, such as the C compiler of a cgo package, can change unseen.
//
// # Stray files
//
// A file an attempt leaves new, untracked and non-ignored in its worktree is one a test wrote outside its temp directory.
// UntrackedFiles lists the untracked files before the attempt.
// StrayLine lists them again after it and renders the line naming the new ones.
// The line's way forward is to move the write under the test's temp directory.
// The caller fails the run on that line.
// A worktree git cannot list is not checked, and UncheckedLine renders the warning that says so, which fails no run.
// Bound: a file another process makes in the worktree while the attempt runs is reported as well.
//
// An attempt may also ask for the files its commands wrote under its root:
// the untracked, non-ignored files that are new after them or whose size, modification time or mode changed.
// A farm run asks for them, since its tree's repository tracks no file, and sends them back to its caller.
// The attempt counts the files the commands deleted, and the entries they wrote that are no regular file.
// It marks the written files unknown when git cannot list them.
// Bound: a write that leaves a file's size, modification time and mode as they were is not seen.
// Bound: the written files leave out git-ignored ones, which the attempt neither lists nor counts.
// A farm run's writes to ignored paths are therefore neither copied back nor named.
// The farm tree's repository tracks no file, so a tracked file that an ignore pattern matches is ignored there too.
// A run on this machine leaves such writes in its worktree.
//
// # Child lifetime
//
// A tier's shell runs through `internal/proc`'s tied child.
// That child ends the tree when the process dies, a hard kill included.
// Bound: the parent-death signal reaches the shell alone,
// so a command the shell forks rather than replaces outlives a hard kill of the caller;
// a tier command that must die with it starts with `exec`.
//
// A command given a tenter confinement runs its line through `lym tenter run` inside that shell.
// tenter passes on only the environment names its policy keeps,
// so the entries the command names as needed inside are set again there, the run marker the process cap reads among them.
// The per-child tag the leftover sweep looks for is not set again and does not reach the processes inside tenter.
// With its namespaces layer, tenter ends every process in its PID namespace once the line ends.
//
// A tier's or the build's shell that exits ends its run with its own exit code.
// This holds even while a leftover process holds its output pipe.
// One example is an MSBuild worker node a crashed `dotnet` left.
// After a bounded delay what is left of the shell's process group is killed.
// Every shell gets an environment entry of its own, `LYM_GATE_CHILD_<pid>_<token>_<n>=1`.
// Each process it starts inherits that entry.
// The token is random per gate process, since a gate in another PID namespace may share its pid.
// Every process carrying it is then killed too.
// A leftover in a session of its own, such as a test host, therefore dies too.
// Bound: a process that cleared its environment, or runs where no environment is readable by pid, escapes that kill;
// on Windows the shell's kill-on-close job ends its tree instead.
//
// A tier's or the build's shell runs at a low CPU priority.
// On Unix the nice value of its process group is set to 10 once it runs,
// and every process it starts inherits it; a group already at a higher nice value keeps it.
// On Windows it starts in the below-normal priority class.
// The calling process keeps its own priority.
// A nice value orders processes only against the others of their own cgroup.
// On Linux the shell therefore also runs in a transient scope of its own, through `proc.RunScopedVia`.
// The scope's `cpu.weight` is 1 against the default of 100,
// so a program in another cgroup wins the CPU over the run.
// On Unix the verb lowers its own soft core file size limit before it starts a shell.
// The new limit is 1 byte, or the hard limit when that is lower.
// The shell and every process it starts inherit that limit.
// At 1 byte the kernel aborts a core dump before it starts a helper such as systemd-coredump;
// a limit of 0 does not stop that helper.
// So under the 1-byte limit no process such a shell starts leaves a core dump or wakes a crash handler.
// The hard limit stays as it was, and a child may raise its own soft limit up to it.
// Bound: a process that leaves its process group before the priority is lowered keeps its own.
//
// # Running a command
//
// RunCommand runs one rendered shell line as a tied child under the guards below and reports what they stopped.
//
// # Running an attempt
//
// RunAttempt runs a whole attempt for a caller that keeps no record of its own:
// the prebuild, then the commands in order under one timeout, then the stray-file check.
// It writes the commands' output and the guards' lines to one writer.
// It hands back the facts only the running machine observes, among them the exit code and what the guards stopped.
// An attempt may run a step of its caller's own once its first command passed, before the next one starts.
//
// An attempt's final override set, FinalEnv, is the last say over the environment of its build and commands.
// It sets and removes variables and appends go flags to GOFLAGS.
// It applies after the tier's env and the test cache flag that opens GOFLAGS, so neither undoes it.
// An attempt may also have the spawn lines of its build and commands name the tier alone.
// They then hold no directory, path or command line.
// So a log of a machine that runs other hubs' trees names none of them.
//
// # CPU watchdog
//
// While a command runs, the watchdog samples its child tree through `proc.TreeSample`.
// A `.test` process that keeps at least 90 percent of one core busy for `gate.busy_quit_sec` gets one SIGQUIT,
// so the Go runtime prints every goroutine's stack and the run reports the package failed long before the tier's timeout.
// The watchdog prints `gateslot.WatchdogLine` after the quit, and a halt names `gateslot.BusyQuitWayForward`.
// The watchdog is off when `gate.busy_quit_sec` is 0 or when the words after `--` carry `-bench` or `-fuzz`.
// It is also off when `LYM_GATE_TEST_PID` in the tier's environment names a live ancestor.
// That ancestor's own watchdog sees these binaries.
// It is off where `proc.TreeSample` is unsupported.
// It watches `.test` processes only, so a `vstest` tier is bounded by its `gate.tiers.<tier>.timeout_min` alone.
//
// # Memory guard
//
// While a command runs, a memory guard samples its child tree through `proc.TreeSample`.
// A `.test` process whose tree holds more than `gate.memory_quit_mb` resident is killed whole with SIGKILL;
// a tree that holds another tree over the cap is spared, and the inner binary is killed.
// The guard also acts when no tree passes the cap and the memory limit the calling process sits under is nearly spent.
// It then kills the largest tree of 1024 MB or more whole.
// That kill is a slice-pressure kill when the gate call's own process tree holds less than half the limit's use:
// other load filled it.
// The tree is the whole call's, so sibling `--copies` copies count as the call's own.
// Its line names the largest other holders of the limit's cgroup, which `proc.ResidentInCgroup` lists.
// It calls the kill an infrastructure stop, whose way forward is to wait for that load to end.
// Each kill prints a line naming the binary, its package directory and the reason.
// An over-limit kill's reason says the processes a test binary starts count toward the limit.
// It splits the tree's memory between the binary and those processes, and names the largest of them by executable.
// Bound: a command in a scope of its own counts toward the caller's limit only at the cgroup levels both share.
// The guard is off when `gate.memory_quit_mb` is 0 or when `LYM_GATE_TEST_PID` names a live ancestor.
// It is also off where `proc.TreeSample` is unsupported.
//
// A tier's `gate.tiers.<tier>.memory_mb` is the memory limit of its command's scope.
// One cap holds its builds and test binaries together.
// A kill at that cap is among the stops, with a line naming the tier and its cap.
// On a host whose user manager cannot cap a scope, the cap limits each process's data segment instead,
// and an allocation past it fails in that process with no cap line.
// This cap holds every process of the command, a `vstest` tier's included.
//
// # Process cap
//
// While a command runs, the cap also lists every process carrying the run's `LYM_GATE_TEST_PID` entry.
// An example is a tmux server a test starts, which leaves the command's tree.
// When the list passes `runProcessCap`, every listed process is killed with SIGKILL at each period.
// It does so until the command ends.
// The cap guards against a test binary that a pinned tmux job or child runs again, re-running its own suite.
// A nested `lym gate test` sets its own entry and counts once toward the outer cap.
// It is unsupported where `proc.PIDsWithEnv` is, and the cap then ends.
package gaterun
