// Package webstercli is the `lym webster` command.
// It drives a pinned plan-format plan through a long-lived Master session that forks one implementer per batch.
// It also holds the file-contract-backed verbs that Master's own prompt drives.
//
// # Modes
//
// In hub mode webster runs inside a lym hub worktree.
// In standalone mode it runs in a plain git checkout with no hub beside it.
// It is lifted to the root of its git repository.
// `--stencils-dir` and `--plan-dir` are read-only overrides in both modes.
// `--target-dir` is standalone-only; hub mode refuses it, since the worktree is the target.
// In standalone mode run boots its own private reed session, since `lym reed up` is a hub verb.
//
// In hub mode each session that ends is recorded in the run's usage, and one that ends done in the hub's session history.
// Each launch takes its expected session time from that history.
// Standalone mode belongs to no hub, so it records no session and expects no time.
//
// # Tents
//
// Hub wiring takes its reed, runner and engine set from `shuttleengines.Access`.
// The hub's strand broker is the dial.
// Inside a tent, run does not drive Master in the process.
// It asks the broker for the `webster` kind for its own worktree.
// It prints the answer's `outcome`, `stuck_reason`, `batches_done` and `summary_title`.
// It prints neither the fabric commit flag nor warnings.
// A join past its keep-warm cap prints the run id and exits 1, and calling run again joins the same run.
// Run refuses `--fresh` inside a tent, since the kind carries no option.
// Standalone mode refuses inside a tent, since a directory outside any hub has no broker.
// Inside a tent the verify fixer is registered under no owner, since the broker registers the host runner itself.
//
// # Validate
//
// validate is not read-only.
// Its resolve pass can canonicalize a `plan:` handle, which rewrites card files.
// It then re-baselines state.json's plan fingerprint.
// With a run in progress, a plan edited since the recorded fingerprint is linted but not re-baselined,
// so an edit is never adopted unseen.
// Its scope follows the run's progress: "whole-plan" before any batch is begun, "pending" after.
//
// # Reset
//
// reset moves the checkout to a recorded target: start, report-head or batch-start.
// It refuses, changing nothing, when the run holds the run lock (except report-head, which Master runs inside its run);
// during a merge, off the task branch, with a dirty tracked path the run did not write;
// or when the remote task branch holds commits the checkout lacks or the remote cannot be read or updated.
// With a start that cannot be moved to, start archives the run record without moving.
// The archive refuses, with the move already made, on a pending finding that names its clearing step;
// re-running converges.
// In hub mode the reset's records commit carries a `Run-Transition` trailer naming the worktree's run,
// so the run's last transition names the code tip the reset moved to, not the tip it dropped.
// The verb then pushes the pair's records before it returns, waiting for a push already running.
// A sync that fails after the records commit landed still pushes it before the verb refuses.
// A push that fails is reported in `push_error` and leaves a failed-push record, which holds the run.
// A push that finds the run taken over by another machine fails the verb, with the reset already made.
//
// In standalone mode reset moves HEAD with git's keep form and touches no remote.
// If the checkout rewrite fails after the remote moved, the error envelope carries `partial` true;
// re-running converges.
//
// # Recover-batch, fix-verify and fix-plan
//
// recover-batch exits non-zero whenever its terminal record is not done.
// A stuck or dead digest goes out as an error envelope carrying the same fields as a done one, and names the way forward.
// A done digest and a running snapshot exit 0, and Master reads the digest fields, never the exit code.
// A call that spawns the recovery strand waits for its provider to come up before it watches the strand,
// and fabric-commits state.json at once, so the strand survives a crash.
//
// A batch failed on its done-checks alone is re-checked before any recovery spawns, and the re-check spends none.
// It runs over a clean worktree at the commit the batch failed at, or above it by parent merges alone.
// When the checks now pass, as once a parent decision drops the Create target that failed them, the batch is recorded done.
// When they fail again, the batch is re-failed on the new findings and the call goes on to spawn.
//
// A batch the post-batch checks reject after a recovery is saved and committed as terminal failed.
// Its error names "lym webster recover-batch NN", which re-runs the batch,
// unless a later card still references a symbol the batch deletes.
// A call that finds that before spawning refuses with `batch_failed` true and the plan edit as its way forward.
//
// fix-verify runs the cold verify-gate fixer.
// fix-plan runs the cold plan fixer after begin-batch refuses with `plan_conflict`.
// A dead fixer exits non-zero with a message naming the way forward.
//
// # Run as a library call
//
// RunAndSync runs the hub worktree's webster run and its records' fabric commit, as `lym webster run` does.
// Its one production caller is the host runner that runs a brokered webster run for a confined session.
//
// # Run ownership
//
// A bracket verb, begin, await, record and recover-batch, fix-verify and fix-plan, is Master's own call under a live run.
// A call from a Master strand while no `lym webster run` holds run.lock refuses before it reads or writes anything.
// The refusal carries `run_ended: true`.
// A call whose run.lock probe fails also refuses, with the way forward of re-running the verb and no `run_ended`.
// Any other caller, such as manual driving from a shell, gets a warning on the envelope instead.
//
// # Tests
//
// The verbs decide through webstercore's rules and carry out what those rules answer,
// so each corner of a decision is a table row there.
// Here a shared rig copies a hub holding one pair from a template and wires the CLI over it as the pre-run does.
// Broad flows over that rig drive the bracket verbs, reset on the host and in a tent, the wiring and pre-run,
// and the verify verb against real shell processes.
// A verb that spawns an agent is in no flow and is tested over a scratch repository with a scripted engine and reed.
package webstercli
