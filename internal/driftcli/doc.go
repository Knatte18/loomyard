// Package driftcli builds the `lym drift` group over internal/driftengine.
// The verbs are `check`, `amend`, `capture`, `defer`, `status` and the hidden `capture-child`.
// The engine holds every rule and is handed paths and seams; this package resolves the worktree and builds them.
//
// Every verb resolves its worktree with lymcwd.Resolve and runs only inside the worktree of a run with Drift rows:
// a tapestry or darn run, or a sampler run whose Drift rows are on,
// so the module is hub-only and internal/cliwire does not serve it.
// `check` carries the role audience, since any session of the run's worktree runs it;
// `capture`, `amend`, `defer` and `status` carry the operator audience, and `capture-child` the internal one.
// The envelope carries a verb's result under its own name,
// and a refusal goes through output.Err with the engine's message, which names its way forward.
//
// # Capture
//
// `capture` checks the main capture's precondition.
// It then starts `<this binary> drift capture-child` detached in the worktree's anchored directory with breakaway.
// The call returns once the child's capture record carries the child's pid.
// A record that already reads failed then fails the call with driftengine.FailedCaptureError,
// so a capture that ended before the call returned exits non-zero with its stated cause.
// An exit 0 with no baseline file is among those.
// Otherwise the result carries the pid and the record's state.
// The child holds the capture's named job and runs the capture under the capture lock.
// It re-checks the precondition under that lock and releases the job as its last act.
// A capture that ends failed is logged by the child as an error envelope carrying driftengine.FailedCaptureError,
// and the child exits non-zero.
// A child whose cwd is outside a git repository, or is not the anchored directory, fails the same way on a fresh start.
// It marks its error envelope with driftengine.LastingFaultKey.
// It writes nothing to its log once the capture has returned;
// the Drift-Await row may commit the log once the lock is free.
// Under go test the start returns an error and spawns nothing.
//
// # Check
//
// `check` runs driftengine.Check over the worktree.
// It prints, under `check`, whether the drift gate would pass and the skip.
// It also prints each fault, each unexpected cell with its case, identity, old and new value, and the report's findings.
// It runs the compare with no skip list.
// A run not past Drift-Expect prints that no expectation is sealed yet and captures nothing.
// It writes no tracked record, only the scratch capture directory, and decides nothing: Drift-Verify repeats the check.
//
// # Amend and defer
//
// `amend <slug>` and `defer [<slug>]` act on a run from any worktree of the hub.
// They refuse a slug that names no worktree, naming `lym board list`.
// `defer` without a slug acts on the cwd's own worktree.
// Both run a parent-caller check first, as `lym loom decision add` runs its own caller check:
// the caller's strand name, from agentname.StrandNameEnv, passes when it is empty, as in the operator's own shell;
// it passes when it is an orch on the run's beam chain above the pair, or the orch the pair's notices go to;
// it is refused, naming the parent and the operator's shell, when it is another session;
// a chain or parent that cannot be resolved refuses a caller neither one admits, naming the error.
// `defer` alone also admits a session that sandboxhub.MayDefer permits for the worktree's hub:
// a run session or an orch of a hub that lists this hub in its sandbox list.
// It counts that session as the run's parent.
// A permit that cannot be read refuses the caller, naming the cause.
// Bound: the check rests on the strand name and on the shell guard that refuses setting lym's strand variables.
// `amend` takes exactly one of `--entries <file>`, `--restore`, `--discard` or `--accept <checkout>:<path>`.
// It calls driftengine.Amend; `--accept` may be given more than once.
// It refuses a file it cannot read, naming its path.
// `defer` calls driftengine.Defer.
// Both write their record through the records guard.
//
// # Status
//
// `status` prints the scope record, the capture record, and whether the capture lock and the compare marker are held.
// It also prints the diff mode, which is the scope record's or, while none is recorded, drift.yaml's.
// Under `lines` it also prints `compare_ignored: true`, since the compare command never runs under that mode.
package driftcli
