// Package proc provides cross-OS primitives for child-process window visibility and detachment.
// It also reads a process's liveness, start time, CPU time and ancestry.
//
// On Windows, HideWindow suppresses the console window.
// Detach additionally creates a new process group,
// so the child survives parent exit and is unaffected by the parent's Ctrl-C signal.
//
// The per-child and named Windows jobs admit breakaway.
// Only a DetachBreakaway start leaves them, and every other descendant still ends with its job.
//
// ConfigureGroupKill and ConfigureGroupTerminate make a command's cancel end its whole process group.
// Windows has no process group to signal here, so both kill the command alone and report ErrNoProcessGroup.
//
// IsAlive reports whether a pid answers a signal, which a zombie still does;
// IsRunning reports whether it is alive and not a zombie,
// so a process that exited but was not yet reaped counts as gone.
// IsZombie reports whether a pid is such a process, which on Windows none is.
// AwaitExec waits until a forked child runs its own program,
// so a caller acts on the child only after what its parent's code does in it between fork and exec.
//
// Reap waits on a started command in the background,
// so a detached child its starter never waits on leaves no zombie.
// ReapInheritedChildren waits in the background on every child the calling process has:
// a process that re-execs itself keeps its children but not the goroutines that waited on them,
// so the new image calls it before it starts a child of its own.
//
// The process readers are TreeSample, ResidentInCgroup, ListProcesses, ReadProcess, ListStats, PIDsWithEnv and PIDsByEnv.
// A TreeSampler makes the read of TreeSample repeatedly for one tree at a fraction of its cost.
// ResidentInCgroup lists the processes of a cgroup and its descendants with the memory each holds resident.
// They, the signal senders and the cgroup readers work on Linux only.
// On Windows each of these returns errors.ErrUnsupported:
// TreeSample, TreeSampler, ResidentInCgroup, ListProcesses, ListStats, PIDsWithEnv and PIDsByEnv.
// PathsInUse tells which of some paths a live process uses, so a caller can leave them in place.
// It returns errors.ErrUnsupported on Windows too.
// HasRunnableThread tells a process that waits for a CPU from an idle one, also on Linux only.
// ReadProcess and HasRunnableThread are false there.
// IsAncestor and IsAncestorOf work there.
// SignalProcess only kills, SignalGroup returns ErrNoProcessGroup and QuitProcess returns errors.ErrUnsupported.
// SignalProcess, SignalGroup and QuitProcess return the raw syscall error.
//
// StartTime is exact but in ticks since boot, and unreadable on Windows.
// CreationTime gives a time of day on both systems, so a caller can compare it with a file's time.
// On Linux it moves with the clock, so never compare two reads of it for equality there.
// StartReading picks the exact one of the two for each system, for a record to hold beside a pid.
// RecordedProcessRuns tells from such a record whether its process still runs, and not a later one under the pid.
//
// BootID changes at a boot and not with the clock, so two reads equal tell that no boot lay between them.
// It reports false on Windows.
//
// PIDNamespace names the namespace the caller's pids count in, so a caller can tell a recorded pid it cannot look up.
// PIDInNamespace translates such a pid into the caller's own, for a process in a namespace below the caller's.
// Both report false on Windows.
//
// ReadTaskLimit and ReadMemoryLimit return the cgroup v2 limit closest to being reached.
// They look over the calling process's cgroup and its ancestors.
// They let a caller hold back new work before every fork fails or the memory runs out.
// They find none on Windows or a cgroup v1 host.
//
// RunMemoryCapped runs a command with the memory of its process tree capped.
// RunMemoryCappedVia does so through a caller's own start and wait.
// It also reports a kill of any process of the tree at the cap.
// On Linux the command runs in a transient scope of the systemd user manager, started through `systemd-run`.
// The scope has no swap, so at the cap the kernel kills the command alone.
// A scope not held to the cap never runs the command.
// The call reports a kill at the scope's own limit.
// A kill at the limit of an enclosing cgroup or of the host is no such kill.
// A kill at the cap never fails the scope with the result `oom-kill`,
// which KDE Plasma's out-of-memory notifier reports as a host low on memory.
// The command keeps its pid and process group, so a group kill still reaches it.
// Every process left in the scope is killed once the command ends, however it ends, or the calling process dies.
// That reaches a process that left the command's group and cleared its environment.
// Bound: a process that moved to another cgroup, as one in a scope of its own, is left running.
// Where the user manager cannot cap a scope's memory, `RLIMIT_DATA` limits each process's data segment instead.
// An allocation past that limit fails in the process, and the call reports no kill.
// On Windows the command runs in a kill-on-close job object with a job memory limit.
// That limit fails an allocation the same way.
// RunScopedVia runs a command in such a scope through a caller's own start and wait, with a cap or with none of its own.
// The scope's `CPUWeight` is 1, against the default of 100.
// Sibling cgroups share a busy CPU by their weights whatever the nice values inside them,
// so a program of another cgroup, such as a desktop application, wins the CPU over the command.
// With no cap of its own, the scope keeps the `memory.max` and `memory.swap.max` of the caller's own cgroup.
// So a cap on the session the command leaves still holds.
// It starts the command in place, with neither a scope nor a weight, where no scope can be started or reached.
// A cap that could not be set returns an error wrapping `ErrMemoryCap`.
// So does a scope that never ran the command, or one whose `memory.max` is not the cap.
// MemoryCapCoversTree reports whether the cap bounds a command's whole tree as one.
// Only the data segment limit does not.
// proc cannot log, so the caller logs the command it hands over and its end.
// The one-time probe's `systemd-run` spawn goes unlogged; a caller sees only its outcome, through MemoryCapCoversTree.
// So does the scope started ahead of a command with no cap to keep, whose outcome is where the command runs.
//
// CapProcessMemory moves a process that is already running into a new transient scope with a memory cap and no swap.
// It asks the systemd user manager over D-Bus through `busctl`.
// Where the environment names no user bus it spawns nothing, and its error wraps `ErrNoUserBus` beside `ErrMemoryCap`,
// so a caller tells a host that never caps from a cap that failed.
// It waits until the process has joined the scope and checks the scope's `memory.max`.
// The scope's `OOMPolicy` is `continue`, so a kill at the cap ends one process and leaves the rest running.
// The scope sets `Delegate=yes`, so a program in it may make child cgroups below it, as systemd requires.
// ProcessCgroup reads the cgroup a process runs in, so a caller tells a process already in its scope.
// ProcessOOMKills reads a process's cgroup and the OOM kills its `memory.events` counts.
// OOMKillsInCgroup reads the name and pid of each process the kernel journal records as OOM-killed in a cgroup.
// It reads through `journalctl`.
// All three are Linux only, and the caller logs their spawns.
//
// IsSpawnAgain reports whether a start failed on a temporary resource shortage, EAGAIN from fork or exec.
// NoteSpawnAgain records the time of each such refusal process-wide, and LastSpawnAgain reads it back,
// so a caller that sees a later failure can judge whether a host resource shortage preceded it.
// IsSpawnBusy reports whether a start failed because the executable was open for writing, ETXTBSY.
// A deploy that rewrites the binary in place causes it.
//
// BuildServerOffEnv is the environment that stops a .NET build leaving MSBuild nodes or servers running.
package proc
