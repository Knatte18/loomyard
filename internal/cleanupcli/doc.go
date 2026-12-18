// Package cleanupcli implements `lym cleanup [--apply]`, the routine removal of the hub prime's leftover state.
// It only calls each owning module's cleanup function in-process, so no module learns another's state.
// It has no engine package of its own.
//
// # The verb
//
// Without `--apply` it is a dry run that lists, per segment, what `--apply` would remove, with `"applied": false`.
// Every segment computes its candidates with the same function in both modes.
// It runs from the hub's prime worktree and from any beam, acting on the prime's location in both.
// After resolving the cwd it applies the batten prime-or-beam guard, before any segment runs.
//
// # The origin reconcile
//
// After the prime check and before any segment, the verb runs `fabricengine.ReconcileOrigin` over the hub scope.
// It prints the report as `reconcile`, beside the `mutations` and `partial` pair of a mutating verb.
// `mutations` carries the reconcile's record only, empty in the dry run;
// the segments keep reporting their own removals under their own keys.
// `partial` is true exactly when the envelope is an error and the record is non-empty.
//
// Without `--apply` the reconcile only judges:
// it moves, replays and tears down nothing, tracking refs included.
// A diverged Bolt or prime records branch is reported as needing a replay, and nothing is refused;
// the report names each move and teardown that accounts for `--apply`'s segments listing fewer.
// A reconcile error is printed as `reconcile_error` and the segments run.
//
// With `--apply` the moving reconcile runs first, and the segments compute their candidates from the reconciled state.
// A stop on Bolt or on the prime's records branch refuses the verb with the report and runs no segment.
// The refusal names the stopped branch's way forward.
// For a dirty, gone or busy-on-a-write-lock stop it adds `then re-run lym cleanup --apply from the prime`.
// A reconcile error refuses `--apply` the same way, naming the error.
// An entry owned by another machine is only reported, through the summary, and its pair is not torn down.
// The reconcile's teardown covers ended entries alone.
// A stop on a pair is only reported, and an unreachable origin is a `warning` with the segments run.
// Under an operator's live hub pause the reconcile's network calls wait at the network gate until the lift.
//
// The teardown seam of an ended run extends the hub's seams with the hibernate wake hold.
// Once the pair's uncommitted paths are snapshotted, tender lifts a live pause entry of the slug by identity;
// the entry's caller must be the hibernate request's wake.
//
// # The segments
//
// The segments run in this order.
// A failing segment never stops the later ones: its error goes into its own result,
// and the verb exits non-zero naming the failed segments.
//
//   - batten: `battencli.Cleanup`, the done runs' records and scratch and aged orphan scratch.
//   - board: `lym board prune`'s behavior over the hub board.
//   - orch: `orchengine.CleanupHandoffs` over the prime's orch and each beam's.
//     It removes nothing outside the idle phase.
//   - scratch: this package's own segment, below.
//   - logs: `logger.SweepDir` over the prime's anchor and the Bolt checkout, with the bounds the exit sweep picks,
//     then `gateslot.SweepRunLog` over the Bolt checkout's gate run log, with the bounds each gate run's write applies.
//   - buildcache: `buildcache.Trim` for the language row the hub's gate config names.
//     It lists counts and bytes, never paths, since a build cache holds hundreds of thousands of entries.
//   - temp: `lymtemp`'s sweep of the dead owners' run directories,
//     and of the session directories whose owner path is gone,
//     failing when the root fails its checks or the sweep reports a failure.
//     On Linux a directory the user is denied removing is removed by `rm -rf` run by `unshare --map-auto --map-root-user`,
//     as the root of a user namespace that maps the user's subordinate ids,
//     so a tree a killed process left owned by a subordinate id is removed too.
//
// # The scratch segment
//
// The `.scratch/` directory at the prime's anchor belongs to no other module, so this package owns its cleanup.
// Fabric wires `<anchor>/.scratch` as a link into the prime pair's records `.lym`.
// The segment reads and removes the direct children of what the link points at, and it never removes the link itself.
// A direct child of it is removed when two conditions hold:
// nothing under it has changed for the retention age, which matches the default age of the logger's trace sweep;
// and no board entry that is not done cites its `.scratch/<name>` path in its title, brief or body.
// A link directly under `.scratch/` is judged on its own modification time and removed as a link, never followed.
// Only direct children of the prime's `.scratch/` are touched, and only after the board has been read.
//
// # The bound
//
// The verb removes nothing a segment's own verb would refuse to remove:
// every refusal and skip lives in the module function both call.
// This package adds only flag parsing, the prime check and output.
// It adds no `--force`.
// It touches no remote except the records push batten cleanup spawns and the board push board prune already makes.
// No landing or batten row calls it.
// It does not call `lym fabric prune` or `lym fabric cleanup`.
package cleanupcli
