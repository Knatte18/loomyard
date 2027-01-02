// childdoc.go holds the package documentation's sections on the processes a tier run starts:
// their tent, their end and priority, and the CPU, memory and process guards over them.

// # Tents
//
// While `tent.gates` is on, every run of a hub's call on this machine starts its commands in a tent, its build included.
// A tier that `tent.outside_tiers` names runs outside, and so does its build.
// A call from inside a tent, which `agentname.DoorEnv` marks, may start no such tier, by whatever flag, key or card.
// It is refused before anything runs, and so is a detached run or a verify line that such a call starts.
// Such a call is also refused every worktree but its agent's own, a repository inside that one included.
// A call of an orch may start such a tier, in any worktree of its hub, and so may the runs the orch starts.
// A call from inside a tent is refused as well when it is found to be in no hub, whatever its path.
// The scope reader that runs cargo over a project's build config runs in the call's tent too.
// The one of dotnet runs no program: it reads the project files.
// The `go list` runs stay outside, since they build and run nothing of the project.
// A run in a tent gets the hub's `env` module, the tier's `env` and the gate's own variables.
// It gets nothing else of the call's environment, and no provider account.
// A run's record says in `tent` whether it ran in one, and a run on the farm says false.
// A run or build whose tent did not start judged no code: it has no verdict, and the call ends with a refusal.
// The call's stderr then holds the line of `gateslot.CauseTentRefused`.
// Bound: a program a tent does not hold fails the run as a missing program does, since the tent itself started.
// Bound: the watch over temporary files does not see a tent's own `/tmp`.
//
// # Child lifetime
//
// A tier's shell ends when the verb dies, a hard kill included.
// On a terminating signal, including one sent to the verb's own group, the verb kills the shell's whole tree.
// It releases its slots and exits with 128 plus the signal number.
// Bound: where the shell runs in no scope of its own, the parent-death signal reaches the shell alone,
// so a command the shell forks rather than replaces outlives a hard kill of the verb there;
// a tier command that must die with it starts with `exec`.
//
// A tier's or the build's shell that exits ends its run with its own exit code.
// This holds even while a leftover, such as an MSBuild worker node a crashed `dotnet` left, holds its output pipe.
// After a bounded delay the verb kills every process left in the shell's scope, and what is left of its process group.
// Every shell gets an environment entry of its own, `LYM_GATE_CHILD_<pid>_<token>_<n>=1`, inherited by what it starts.
// The token is random per gate process, since a gate in another PID namespace may share its pid.
// The verb then also kills every process carrying that entry.
// A leftover in a session of its own, such as a test host, therefore dies too.
// The same holds for a shell a timeout, a terminating signal or a memory kill ended.
// Bound: with no scope of the shell's own, a process outside the group with no readable environment escapes that kill;
// on Windows the shell's kill-on-close job ends its tree instead.
//
// The `go list` that expands a tier's package pattern sets `GOTOOLCHAIN=local` and appends `-mod=readonly` to GOFLAGS,
// so the worktree's go.mod picks no other Go release and the listing rewrites neither go.mod nor go.sum.
//
// A tier's or the build's shell runs at a low CPU priority.
// So do the `go build` of a prebuilt `lym` and the `go list` that expands a tier's package pattern.
// On Unix the verb sets the nice value of each one's process group to 10 once it runs,
// and every process it starts inherits it; a group already at a higher nice value keeps it.
// On Windows each starts in the below-normal priority class.
// The verb itself keeps its own priority.
// A nice value orders processes only against the others of their own cgroup.
// Sibling cgroups share a busy CPU by their `cpu.weight`, whatever the nice values inside them.
// So on Linux a tier's or the build's shell also runs in a transient scope of its own.
// The scope's `cpu.weight` is 1 against the default of 100.
// A program in another cgroup, such as a desktop application, then wins the CPU over the run.
// The build's shell has no cap of its own, and neither has a tier's shell with no `gate.tiers.<tier>.memory_mb`.
// Such a shell's scope takes the `memory.max` and `memory.swap.max` of the cgroup the verb runs in.
// A cap on the session that started the verb therefore still holds the shell.
// A kernel kill at that carried cap prints a line naming the shell and the session's cap.
// It fails the tier, which is never rerun; the build's exit code alone still decides the build.
// A shell that does not start in its scope is a refusal naming the scope and its way forward.
// The shell runs in the verb's cgroup, at the nice value alone, where the user manager cannot cap a scope's memory.
// It does so too when the shell's environment names neither `DBUS_SESSION_BUS_ADDRESS` nor `XDG_RUNTIME_DIR`.
// So it does when the verb's cgroup sets no `memory.max` and no scope starts with the shell's environment.
// Bound: the `go build` of a prebuilt `lym` and the `go list` that expands a tier's pattern stay in the verb's cgroup.
// Bound: the other `go list` runs of a call, such as those that derive its scope, keep the verb's priority.
// On Unix every shell starts under a soft core file size limit of 1 byte, or a lower hard limit.
// Under the 1-byte limit no child, even one a test ends with SIGABRT, leaves a core dump or wakes a crash handler.
// The hard limit stays, so a child may still raise its soft limit up to it.
// Bound: a process that leaves its process group before the verb lowers the priority keeps its own.
//
// # CPU watchdog
//
// The verb runs a CPU watchdog over each tier's command unless `gaterun.WatchdogApplies` turns it off.
//
// # Memory guard
//
// The tier's log and failure report carry the line of each kill.
// A tier whose only stops were slice-pressure kills, and that failed nothing else, is rerun once;
// after any other guard kill the tier is never rerun.
// A kill at a tier's `gate.tiers.<tier>.memory_mb` fails the run, and the tier is never rerun.
// A command that cannot be started under the cap is a refusal naming the cap and its way forward.
//
// # Process cap
//
// A tier that trips the process cap fails with a line naming the cap and the way forward.
// It is never rerun as a resource shortage.
package gatecli
