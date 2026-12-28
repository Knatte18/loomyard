// Package driftcli builds the `lym drift` command group.
// The verbs are `check`, `amend`, `capture`, `defer`, `status` and the hidden `capture-child`.
//
// Every verb works only on the worktree of a run with Drift rows:
// a tapestry or darn run, or a sampler run whose Drift rows are on,
// so the module is hub-only.
// `check` carries the role audience, since any session of the run's worktree may run it;
// `capture`, `amend`, `defer` and `status` carry the operator audience, and `capture-child` the internal one.
// The envelope carries a verb's result under its own name.
//
// # Shared seams
//
// The package exports the seams and requests built over one worktree:
// `RecordsDeps`, `WorktreeDeps`, `MainCaptureRequest` and `SpawnRequest`.
// They hold the one set of time limits and the precondition a started main capture judges under its lock.
// The run status, the branch point and the dirty paths are the caller's own.
// A verb measures the branch point from the parent branch the origin record names, for a review pair too.
//
// # Capture
//
// `capture` starts `<this binary> drift capture-child`, which runs the main capture,
// detached in the worktree's anchored directory.
// The call returns once the child's capture record carries the child's pid.
// Unless the capture has already failed, the result carries the pid and the record's state.
// The child runs the capture under the capture lock.
// A child still queued for its gate slot when the call returns captures also at a resumed or paused Drift-Await.
// A failed capture is logged by the child as an error envelope carrying driftengine.FailedCaptureError.
// The child marks its error envelope with driftengine.LastingFaultKey
// when its cwd is outside a git repository, or is not the anchored directory, since a fresh start fails the same way.
// The child must write nothing to its log once the capture has returned,
// since the Drift-Await row may commit the log once the capture has released its locks.
// Under go test nothing is spawned.
//
// # Check
//
// `check` prints, under `check`, whether the drift gate would pass and the skip.
// It also prints each fault, each unexpected cell with its case, identity, old and new value, and the report's findings.
// It runs the compare with no skip list.
// A run not past Drift-Expect prints that no expectation is sealed yet and captures nothing.
// It writes no tracked record, only the scratch capture directory, and decides nothing: Drift-Verify repeats the check.
//
// # Amend and defer
//
// `amend <slug>` and `defer [<slug>]` act on a run from any worktree of the hub.
// `defer` without a slug acts on the cwd's own worktree.
// Both run a parent-caller check first:
// the caller's strand name, from agentname.StrandNameEnv, passes when it is empty, as in the operator's own shell;
// it passes when it is an orch on the run's beam chain above the pair, or the orch the pair's notices go to.
// `defer` alone also admits, for the worktree's hub,
// a run session or an orch of a hub that lists this hub in its sandbox list.
// It counts that session as the run's parent.
// Bound: the check rests on the strand name and on the shell guard that refuses setting lym's strand variables.
// `amend` takes exactly one of `--entries <file>`, `--restore`, `--discard` or `--accept <checkout>:<path>`.
// `--accept` may be given more than once.
//
// # Status
//
// `status` prints the scope record, the capture record, and whether the capture lock and the compare marker are held.
// It also prints the diff mode, which is the scope record's or, while none is recorded, drift.yaml's.
// Under `lines` it also prints `compare_ignored: true`, since the compare command never runs under that mode.
package driftcli
