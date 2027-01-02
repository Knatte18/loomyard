# Verdict: drift-await-stuck-half-write

| Review | Id | Severity given | Kind | Impact | Holds | Match | Problem in one line |
|---|---|---|---|---|---|---|---|
| A | F1 | BLOCKING | defect | medium | valid | none (B's `## Rejected`, third item, calls `amend --restore` the way out without seeing that it is refused) | A records `Mismatch` at Drift-Await is returned as an error, so the run is `failed`, not `blocked`, and the `amend --restore` the refusal names is refused, as is `drift defer` |
| A | F2 | MEDIUM | scope | low | valid | B-F1 full | The record's own test is not added and would still fail at `amend --restore` after a pass that recovered by itself |
| A | F3 | LOW | defect | low | valid | B-F5 full | The nothing-to-restore refusal suggests `--entries`, which Drift-Await and Drift-Expect refuse |
| A | F4 | LOW | docs | low | valid | B-F4 full (B also names `doc.go` and `ErrRecordsDiffer`, A also names `Amend`) | Doc comments still say that any difference from the records commit blocks a write |
| A | F5 | NIT | defect | low | valid | none (B considered and rejected it) | A failed final `clearStage` reports a committed write as failed, so a retried amendment is recorded twice |
| B | F1 | BLOCKING | scope | low | valid | A-F2 full | The record's own test is not added and would still fail at `amend --restore` after a pass that recovered by itself |
| B | F2 | BLOCKING | test | low | false | none (A reports the gate green) | A `TestPlacement` row in `internal/gatecli` failed once in the gate run |
| B | F3 | MEDIUM | test | low | valid | none (A considered the fake store and rejected it) | No test fails when `dropStoppedWrite` stops committing, since the fake store commits unchanged content too |
| B | F4 | LOW | docs | low | valid | A-F4 full | Package doc and doc comments still say that any difference from the records commit blocks a write |
| B | F5 | LOW | defect | low | valid | A-F3 full | The nothing-to-restore refusal suggests `--entries`, which Drift-Await and Drift-Expect refuse |
| B | F6 | LOW | defect | low | valid | none (A considered and rejected it) | A second kill between restore and commit in `dropStoppedWrite` can lose the trailer of a later write of the same bytes and give a false `Mismatch` |

## Valid high and medium problems

**P1** medium, raised by A (F1).

- Problem: at Drift-Await a records `Mismatch` ends the pass with an error instead of a Stuck.
  The run is then `failed`, where neither `amend --restore` nor `drift defer` is admitted, and `lym loom resume` fails the same way again.
  The dead end the task describes stays open for a hand edit, and for a stopped write whose staged copies are gone.
  An ordinary stopped write no longer reaches it, so the main goal is met and the impact is not high.
- Evidence:
  - `internal/driftengine/await.go` 47-53 never looks at `records.Mismatch`, and 93-99 returns the refusal of `WriteRecords` as an error.
  - `internal/shedengine/steprules.go` 58-59 and `internal/shedengine/run.go` 378-391 store a failed call as `StateFailed`.
  - `internal/driftengine/amend.go` 146-147 refuses every state but `StateBlocked`, and `deferAdmitted` in `internal/driftengine/verbs.go` 67-69 does the same.
  - `internal/driftengine/expect.go` 91-93 and `internal/driftengine/verify.go` 109-110 return a Stuck for the same state, so Drift-Await is the odd one out.
  - The new rows of `TestAmend` pass a made-up blocked status, so they do not show it.
  - `_lym/landing/summary.md` and the commit message say that `amend --restore` clears this state.
- Cost if landed: the parent or operator of such a run follows the named step, is refused and told to wait for a halt that never comes, and must restore the two files by hand with git.
  It is seldom: it needs a hand edit before the wait is settled, or a stopped write together with a cleaned `.lym` or another machine.
- Shown by: nothing until a run meets the state; it is then loud, as a failed run with a refused way forward.
- Mending later: small, one check in `await` and one table row.
  No work is lost meanwhile, since the committed records can be restored with git.

## False or unsure findings

- B-F2: false as a finding on this change. The diff touches no file in `internal/gatecli`, and the failing row (`internal/gatecli/farmchoice_test.go` 457-474 and its table entry) uses a scripted leaser and reads no drift record. B itself says the failure looks unrelated and was not rerun.

## Counts

A: 5 findings; valid high 0, medium 1, low 4; false 0; unsure 0.
B: 6 findings; valid high 0, medium 0, low 5; false 1; unsure 0.
