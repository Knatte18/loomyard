# Verdict: run-dir-sweep-anywhere

| Review | Id | Severity given | Kind | Impact | Holds | Match | Problem in one line |
|---|---|---|---|---|---|---|---|
| A | F1 | MEDIUM | defect | medium | valid | none | A kept folder with no `run.json` makes `findRunByStrand` report damage for good instead of `ErrNoRunRecord`, so strands with no run record lose their fallback |
| A | F2 | MEDIUM | rule | low | valid | none | The study that reported the fault, and its index entry, still say nothing acted on it, against `docs/research/README.md` |
| A | F3 | LOW | defect | low | valid | B F2 (full) | Five failed-start cleanups in `launch` use `os.RemoveAll`, so a partial removal can lose the marker and leave a remainder no sweep clears |
| A | F4 | NIT | docs | low | valid | B F1 (part) | The lock-file comment in `madeForRun` states an aim the other scans of the same root defeat |
| B | F1 | LOW | defect | low | valid | A F4 (part) | Foreign folders still get a `run.json.lock` at a start, through `newestPredecessor` and through `madeForRun` for a folder with its own `run.json` |
| B | F2 | LOW | defect | low | valid | A F3 (full) | The start failure paths bypass `removeRunDir` and can leave an unmarked remainder for good |

Notes on the matches:

- A F1: B notes that old unmarked run directories are kept for good, but neither raises nor dismisses the effect on lookups.
- A F2: B does not mention the study.
- B F1: the loads predate the change, as B says itself.
  It counts as valid because the guard the change adds for this purpose does not reach its aim.
  A names the same scans and the same lock file in F4, but asks only for a new comment.

## Valid high and medium problems

**P1** medium, raised by A (F1)

- Problem: the sweep now keeps every folder that nothing shows to be a run's, but `findRunByStrand` still counts each such folder without a `run.json` as a run directory that could not be read.
  One of them under the root turns every miss into a plain error, and the state no longer ends by itself.
- Evidence: in `internal/shuttleengine/rundir.go`, the loop of `findRunByStrand` does `unreadable++` on `!found`, and any count above zero returns an error that does not wrap `ErrNoRunRecord`.
  `sweepOrphans` skips on `!madeForRun(runDir)`, where the old code removed such a folder once it was past the age guard.
  `RunDirs` (line 99) lists every directory but the manifest copies.
  Callers that depend on `ErrNoRunRecord`: `interruptEngine` (`run.go:1207`), `Send` (`run.go:1278`), `SessionIdle` (`session.go:339`), `strandSessionID` (`currentsession.go:168`) and `RecordInterruptedStop` (`stop.go:230`).
  Strands with no run record are a supported case: these callers fall back to the live strand's provider or the strand's own session.
- Cost if landed: for a strand with no run record, sending and interrupting are refused, looking up the session to resume fails, and recording an interrupted stop returns an error.
  The message wrongly suggests a damaged record of a live run.
  It hits every such call in a worktree whose root holds an ordinary folder, which is the setup this change means to make safe.
  It also hits a default root that holds one unmarked run directory without a `run.json` from before the change, which should be rare.
  Strands with a readable run record are found as before.
- Shown by: no compile gate or existing test.
  A later send, interrupt or resume of a strand with no record would show it at once as an error, but only in a worktree with such a folder, and the message points at the wrong cause.
- Mending later: small, one condition in `findRunByStrand` and its comments.
  Nothing is lost meanwhile; removing the folder by hand or fixing the code restores the calls.

## False or unsure findings

None.

## Counts

A: 4 findings; valid high 0, medium 1, low 3; false 0; unsure 0.
B: 2 findings; valid high 0, medium 0, low 2; false 0; unsure 0.
