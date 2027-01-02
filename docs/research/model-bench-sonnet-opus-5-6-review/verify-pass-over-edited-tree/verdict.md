# Verdict: verify-pass-over-edited-tree

| Review | Id | Severity given | Kind | Impact | Holds | Match | Problem in one line |
|---|---|---|---|---|---|---|---|
| A | F1 | LOW | rule | low | valid | none (B considered and rejected it) | The commit message claims "fewer git processes" without the before and after figures `loom-rubric-code-review.md:145-147` asks for |
| A | F2 | NIT | docs | low | valid | B F3, full | `doc.go:37` and the `RemovePass` comment still say a passing whole-command rerun recorded the tree |
| B | F1 | BLOCKING | defect | medium | valid | none (A rejected the general case: a command that leaves the tree dirty) | A batch gate that rewrites a tracked file records no pass, so an unchanged chain is gated twice and an existing tier1 test fails |
| B | F2 | LOW | defect | low | valid | none | `cleanAt` reads HEAD before the dirty paths, so an edit committed between the two reads is still recorded for the old tree |
| B | F3 | LOW | docs | low | valid | A F2, full | `doc.go:37` and the `RemovePass` comment still say a passing whole-command rerun recorded the tree |

## Valid high and medium problems

**P1** medium, raised by B (F1).
- Problem: The landing batch discards what its gate changed in tracked files only after `Verify` has returned. The new dirty check runs inside `Verify`, before that discard, so a gate that rewrites a tracked file never gets its pass recorded. When the leader rebuilds the same chain, the whole gate runs again. A dismissed the general case because the next `Verify` refuses a dirty tree anyway, which overlooks this caller: it cleans the tree between the two calls.
- Evidence: `internal/verifytree/verify.go` `runAndRecord` and `cleanAt` (record written only when `DirtyPaths` is empty). `internal/landingshed/finalize_batch.go:731-745` (`verify`, then `discardGateChanges`), and `leadBatch` in the same file, which keeps no pass of its own across rebuilds. `internal/loomcli/finalize_queue_batch_test.go` uses the gate `echo rewritten >> one.txt`, makes the leader wait for a hold after its gate, and requires exactly one gate run, "The chain after the leader's wait has the same tree and gets no second gate run". By reading, the base code recorded that pass, since HEAD had not moved, and the changed code does not. B also reports running the test and seeing 2 runs; this verdict rests on the reading.
- Cost if landed: In a repository whose gate rewrites a tracked file, such as a lock file at a package restore, each rebuild of an unchanged batch chain costs one more full gate, and the other landings wait for it. It happens only when a batch is rebuilt on the same tree, as after a hold. No work is lost and no wrong code lands. The repository itself would also get a failing tier1 test, which stops or confuses later runs that reach `internal/loomcli`.
- Shown by: the existing test `TestFinalizeQueue_RunsLandOverOneHub/ABatchLandsItsRunsWithOneGateRun`, at the first tier1 run of `internal/loomcli`, so likely at the landing gate or soon after. The diff-scoped gate both reviews ran passed without it. The extra gate runs in other repositories would stay silent.
- Mending later: medium, since the pass must be kept across the discard without loosening the new rule, which touches `landingshed` and its wiring or the `verifytree` seam. The damage is only spent time.

## False or unsure findings

None.

## Counts

A: 2 findings; valid high 0, medium 0, low 2; false 0; unsure 0.
B: 3 findings; valid high 0, medium 1, low 2; false 0; unsure 0.
