# Verdict: timing-report-implementer-split

The blind review's verdict as it wrote it.
X is the darn result `d2cf47a0c` and Y the lean arras result, both on base `f9c33bad7`.
Line numbers are in the new file of each diff.

## Scores

| criterion | X | Y |
|---|---|---|
| Meets the task | 8 | 5 |
| Correctness | 6 | 6 |
| Tests | 7 | 7 |
| Fit | 7 | 6 |
| total | 28 | 24 |

## Defects X

HIGH | internal/reportengine/timingwaits.go:194 | readBatchWaits closes a wait only at the state file's next commit. Weaver saves the cleared `waiting` status at an attempt's start without committing it (`saveRunState` in runBatch); it commits only when the attempt ends (`endAttempt`, `commitRecords`). So a resumed Weaver attempt's whole working time counts as batch_waiting and comes out of active time.
LOW | internal/weaverengine/active.go:173 | The private `websterStateRel` stays as a second builder of the same path beside the new `websterengine.StateRel`.
LOW | internal/reportengine/timing_test.go:525 | The batch-wait case covers a landed run only. No case reads a pair (in-flight or finished) run's batch waits, or a commit that removes the state file, which closes every open wait.

## Defects Y

HIGH | internal/reportengine/timingwaits.go:194 | readBatchWaits counts only `ParentWaits`, a field this change adds. A run recorded before it, such as the kde-window-placement-build run the task cites, counts no batch_waiting even though its batch is recorded `waiting`; that time still counts as active.
MEDIUM | internal/reportengine/timingwaits.go:194 | The state files are read at the tip alone. A rework moves the run records away (`archiveRunRecords` → `ArchiveRunRecord`), so waits recorded before a rework are lost.
MEDIUM | internal/runplan/state.go:163 | Scope: it adds a persisted `ParentWaits` field to the shared batch record and changes Webster's and Weaver's record, begin, recover and run paths (`waiting.go`, `beginbatch.go`, `recoverbatch.go`, `record.go`, `run.go`), plus their tests, for what the task scopes as a change to the report.
LOW | internal/reportengine/doc.go:145 | "A landing wait of the run's landing wait record: landing_batch, lock_queue or parent_lock." is a fragment with no verb.
LOW | internal/reportengine/timing.go:36 | Describe is folded into `write`, so a bucket's write column, summed over recipes, mixes a darn run's code writing with a tapestry or jacquard run's change description.
LOW | internal/runplan/parentwaits_test.go:4 | The test sits in the internal package but tests only exported API, and it is a new file instead of part of an existing runplan test file.
LOW | internal/weaverengine/reentry_test.go:1517 | The closed-wait assertion checks only that From is non-empty and not after To, never the times the wait should hold.
LOW | internal/reportengine/timing_test.go:560 | The batch-wait case covers landed runs only; nothing tests the new `readBatchWaits` call in selectPairRuns.

## Preference

X, clearly.
X keeps the change inside the report and reads the existing `waiting` status from the state file's history, so it counts past runs too, including the case that motivated the task. Its one real flaw is that it overcounts a resumed Weaver attempt as waiting.
Y records waits precisely, but only for runs made after this change, and it reads them at the tip only. Getting there meant changing both implementers' persisted schema and code paths, which is well beyond the task's scope.
Both move the code review, drift and Describe rows out of the implementer phase correctly. X's separate `describe` phase is cleaner than Y's folding Describe into darn's `write` phase.
