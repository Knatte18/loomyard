// detachdoc.go holds the package documentation's sections on a gate call that outlasts its caller:
// the detached runner, and the capped call that starts or joins it.

// # Detached run
//
// `lym gate run-detached <run-dir>` is a hidden internal-audience verb: it runs a gate call that outlasts its caller.
// A run lives in `gateslot.WaitDir(anchor)/detach/<key>/<run id>`, under the never-tracked gate directory,
// and its directory holds the request, lease, process claim, tree identity, phase, line, exit and output files.
// A run that a call from inside a tent starts lives in `fabriclayout.TentRunsDir(hub, worktree)/<key>/<run id>` instead.
// No tent can write there, so no program in one changes what the runner reads or what a front prints.
// Such a tent reads a run's long output there.
// The lease is the latest deadline any call wrote, and only an explicit expiry moves it earlier.
//
// Before it runs anything, the runner refuses a directory with no live lease or a missing or malformed request.
// It also refuses a verb it does not run and a claimed run.
// Each refusal names `lym gate test` and `lym gate card-verify` as the way forward.
// One runner alone claims a run, in `process.json`.
// Bound: a direct call reaches only a directory a front made and refuses one its runner claimed,
// so a hand-written lease lets one run start, which ends at that lease.
//
// The runner runs the request as a `--wait` call does, and reports the tier it waits for or runs to `phase.json`.
// It cancels the call once the lease lapses or a terminating signal arrives.
// It kills its tiers and releases its slots as a signal does, and its records carry the abandoned mark.
// A call that ended on its own writes its own code to `exit.json`.
// A lease that lapsed while the call ran appends an abandoned line to `stderr` and writes code 1 and the abandoned mark.
// A lease that lapsed after the call returned abandons nothing.
//
// Each capped call that starts or joins a run records its own wait under the run directory:
// its strand, its start, its deadline and, once it returns, its end.
// `CallWaitsIn` reads one strand's waits, the time it spent waiting on gate calls.
// A wait with no end runs until the earlier of now and the call's deadline.
//
// A call that starts a run removes every run past `detachRunMaxAge` whose runner is not live.
// It looks under its own key and under each other key beside it.
// It skips another key whose lock is held.
// Bound: the key directory itself stays with its lock file, since a process may still open that lock.
//
// # Capped call
//
// A `lym gate test` call without `--wait` from an agent strand is capped:
// it starts or joins a detached runner and waits for the run's result up to the caller role's keep-warm cap,
// so a run that outlasts the cap keeps the agent's prompt cache warm instead of blocking one long call.
// A call is not capped when it gives `--wait` or when `agentname.StrandNameEnv` is empty.
// A call is also not capped in no git worktree, at a resolver cap of zero or inside a slot an enclosing gate run holds.
// Nor is a run agent's `--tier` or `--upto` call that is refused, or made while the gate config does not load.
// Nor is a call from inside a tent for another worktree than its agent's.
// An uncapped call runs in this process; `RunGate` and every call a verify or card-verify line makes are among them.
// Bound: the strand is read from the caller's environment,
// so a forged or absent strand chooses only how long a call blocks, never what runs or its verdict.
//
// A call's key is a hash of the verb, the resolved run directory and the call's words.
// A call from a fixer strand adds its strand name to the hashed words,
// so a fixer's own gate call never joins the run waiting on it and two fixer strands never share one.
// The front joins the key's current run when it is joinable, else starts a fresh one.
// A run is joinable while its lease holds, no front printed its result, and it ended unabandoned or has a live runner.
// A running run whose `tree.json` differs from HEAD's tree and the sorted dirty paths is joined, so no edit drops it:
// the going answer carries `tree_changed: true` and names `--restart`, and the replay prints a stderr line saying so.
// An ended run is joined only over the tree its `tree.json` records, so a call over a changed tree starts a fresh one.
// `--restart` supersedes such a run alone; a fresh run expires its lease, so a live runner of it ends at its next read.
// The front launches `lym gate run-detached <run dir>` detached with the strand name dropped.
// The teardown of a pair ends a runner started in that pair.
// A launch that fails, or a runner that ends or does not claim in time, is a failed start:
// the front exits 1 with a way forward of running the same command again, then with `--wait` where the verb has it.
// A signal ends the front alone with 128 plus the signal number while the runner goes on.
//
// A result without the abandoned mark is printed: `stdout`, then `stderr`.
// A `stdout` past the replay's size bound is named on stderr with its size.
// Its last line is printed when it is a JSON envelope, so the answer reads as one tool result.
// The call exits with the recorded code; a recorded 75 exits 1 after a stderr line saying the code was a test's own.
// A passed cap, and a result with the abandoned mark, answer ok with `done: false` and the phase from `phase.json`.
// The answer carries a message to run the same command again in a turn that does nothing else.
// While the run waits for its slots it also carries `slot_free: false` with each holder's worktree, site and tier.
// A run waiting for a farm's slots carries `slot_free: false` and `farm`, that machine's name, with no holder.
// While a tier's command prints nothing for long, it carries `quiet`, the line naming what the tier still runs.
// The exit code is SlotBusyExit.
//
// A call with `--gate <key>` may wait one long call in place of many short ones:
// the cap is raised to the resolver's long cap.
// That happens when the median wall time of the key's latest full calls exceeds the cap times the resolver's break-even.
// Only the calls of the last day count, and a key with too few of them takes the short cap.
// A call counts toward a host's median only when every tier it ran to a verdict ran on that host.
// Its attempts with no verdict are left out, and the longer of the two hosts' medians decides.
// Bound: an estimate from a few earlier calls can mis-pick, which costs cache money only, never a verdict.
// Bound: the join compares the tree and the dirty paths, not the dirty files' content,
// so an edit to an already-dirty file between two calls with the same words joins with no `tree_changed`.
// Bound: the plan lives under `_lym`, which neither the join nor the dirty check reads.
// So after a plan edit a `--card` call with the same words joins the run of the old plan while its lease holds.
package gatecli
