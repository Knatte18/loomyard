// Package gaterun is the machinery of one tier attempt that `lym gate test` and the farm server share.
// It runs the shell of a tier or of the build as a child tied to the running process.
// It also runs other commands of a run at low CPU priority.
// It builds the prebuilt `lym` and checks an attempt for stray files.
//
// # Prebuilt lym
//
// PrebuildLym builds `cmd/lym` from the worktree root it is told, at low CPU priority.
// The worktree's go.mod picks no other Go release, and the build rewrites neither go.mod nor go.sum.
// With a store directory it keeps the binary there under a name from its content hash.
// Two builds of an unchanged tree then give one path, so go test keeps a re-run cached.
// Told the VCS stamp the build carries, the store also reuses the binary of an unchanged source without a build,
// which spares its link.
// It prunes the entries whose last use is long past, logging each.
// A prune spares every entry a live run holds, so a suspended host that makes a held binary look old loses none.
// RemoveUnheldPrebuilt gives any other cleaner of a store the same rule for one entry.
// Bound: an input the reuse does not read, such as the C compiler of a cgo package, can change unseen.
//
// # Stray files
//
// A file an attempt leaves new, untracked and non-ignored in its worktree is one a test wrote outside its temp directory.
// UntrackedFiles lists the untracked files before the attempt.
// StrayLine lists them again after it and renders the line naming the new ones.
// The line's way forward is to move the write under the test's temp directory.
// Such a line fails the run.
// A worktree git cannot list is not checked, and UncheckedLine renders the warning that says so, which fails no run.
// Bound: a file another process makes in the worktree while the attempt runs is reported as well.
//
// An attempt may also ask for the files its commands wrote under its root:
// the untracked, non-ignored files that are new after them or whose size, modification time or mode changed.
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
// The tree of a tier's shell ends when the process dies, a hard kill included.
// Bound: where the shell runs in no scope of its own, the parent-death signal reaches the shell alone,
// so a command the shell forks rather than replaces outlives a hard kill of the caller there;
// a tier command that must die with it starts with `exec`.
//
// A tier's or the build's shell that exits ends its run with its own exit code.
// This holds even while a leftover process holds its output pipe.
// One example is an MSBuild worker node a crashed `dotnet` left.
// After a bounded delay every process left in the shell's scope is killed, and what is left of its process group.
// Every process carrying the shell's own `LYM_GATE_CHILD_<pid>_<token>_<n>=1` environment entry is then killed too.
// A leftover in a session of its own, such as a test host, therefore dies too.
// The same holds for a shell a timeout, a cancel or a memory kill ended.
// Bound: with no scope of the shell's own, a process outside the group with no readable environment escapes that kill;
// on Windows the shell's kill-on-close job ends its tree instead.
//
// A tier's or the build's shell runs at a low CPU priority.
// On Unix the nice value of its process group is set to 10 once it runs,
// and every process it starts inherits it; a group already at a higher nice value keeps it.
// On Windows it starts in the below-normal priority class.
// The calling process keeps its own priority.
// A nice value orders processes only against the others of their own cgroup.
// On Linux the shell therefore also runs in a transient scope of its own.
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
// While a command runs, the watchdog watches its child tree.
// A `.test` process that keeps at least 90 percent of one core busy for `gate.busy_quit_sec` gets one SIGQUIT,
// so the Go runtime prints every goroutine's stack and the run reports the package failed long before the tier's timeout.
// On a full CPU a spinning binary gets less than that.
// A sample below that share counts the CPU time the binary got when one of its threads is runnable at that moment.
// A sample with no runnable thread restarts the window.
// A spinning binary is therefore quit later than on a free core.
// A healthy binary may have threads that together use more CPU time than the window.
// Such a binary can be quit on a full CPU although it would finish in time on a free one.
// Raise `gate.busy_quit_sec` for it.
// The watchdog prints a line after the quit, and a halt names the way forward.
// The watchdog is off when `gate.busy_quit_sec` is 0 or when the words after `--` carry `-bench` or `-fuzz`.
// It is also off when `LYM_GATE_TEST_PID` in the tier's environment names a live ancestor.
// That ancestor's own watchdog sees these binaries.
// It is off on a platform that cannot sample a process tree.
// It watches `.test` processes only, so a `vstest` tier is bounded by its `gate.tiers.<tier>.timeout_min` alone.
//
// # Memory guard
//
// While a command runs, a memory guard watches its child tree.
// A `.test` process whose tree holds more than `gate.memory_quit_mb` resident is killed whole with SIGKILL;
// a tree that holds another tree over the cap is spared, and the inner binary is killed.
// The guard also acts when no tree passes the cap and the memory limit the calling process sits under is nearly spent.
// It then kills the largest tree of 1024 MB or more whole.
// That kill is a slice-pressure kill when the gate call's own process tree holds less than half the limit's use:
// other load filled it.
// The tree is the whole call's, so sibling `--copies` copies count as the call's own.
// Its line names the largest other holders of the limit's cgroup.
// It calls the kill an infrastructure stop, whose way forward is to wait for that load to end.
// Each kill prints a line naming the binary, its package directory and the reason.
// An over-limit kill's reason says the processes a test binary starts count toward the limit.
// It splits the tree's memory between the binary and those processes, and names the largest of them by executable.
// Bound: a command in a scope of its own counts toward the caller's limit only at the cgroup levels both share.
// The guard is off when `gate.memory_quit_mb` is 0 or when `LYM_GATE_TEST_PID` names a live ancestor.
// It is also off on a platform that cannot sample a process tree.
//
// From the same samples, the guard keeps the most memory the command's tree held,
// and the most the test binaries of each working directory held at once.
// Those are the binaries of go test and Cargo, each with the processes it started.
// A command it has no reading of carries the reason.
// Bound: the guard samples once a second, so a binary that ends sooner may go unread, and a short rise unseen.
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
// While a command runs, the cap also counts every process carrying the run's `LYM_GATE_TEST_PID` entry.
// An example is a tmux server a test starts, which leaves the command's tree.
// When they pass a fixed number, every one of them is killed with SIGKILL, again and again until the command ends.
// The cap guards against a test binary that a pinned tmux job or child runs again, re-running its own suite.
// A nested `lym gate test` sets its own entry and counts once toward the outer cap.
// It is off on a platform that cannot list processes by environment entry.
//
// # Quiet watch
//
// A caller may ask to hear of a command that prints nothing for a while.
// It is told how long the silence has lasted and the command lines of the processes still running, the deepest first.
// It is told again each time the silence has doubled, and it is told once output resumes.
// A caller may name the lines that only repeat that something still runs, and those do not end a silence.
// The watch stops no process.
// For a command that runs elsewhere it watches the output alone, from the moment the caller starts it.
// Such a watch's reports name no command line.
// Bound: a platform that cannot sample a process tree reports the silence without the command lines.
package gaterun
