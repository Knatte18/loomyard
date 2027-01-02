---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: handler
    location: internal/driftengine/await.go#await
    summary: "A records mismatch at Drift-Await leaves the run failed, not blocked, so the amend --restore that the refusal names is still refused and the run stays stuck"
    fix: "In internal/driftengine/await.go, func (p *DriftAwait) await, directly after the early Done check (no scope, scope off or awaited_at set), add: if records.Mismatch { return haltForParent(recordsMismatchReason) }. Both names are unexported members of package driftengine (expect.go, verify.go) and Drift-Expect uses them the same way; Drift-Await has no on_stuck in contracts/recipes/darn-recipe.yaml, so the Stuck blocks the row and admitAmend then admits --restore. State the new Stuck in the doc comment of Call. Add one row to the table of TestDriftAwait in internal/driftengine/await_test.go: setup writes a full scope with WriteRecords, writes the passed capture and the baseline, then overwrites scope.json by hand with a value that has no awaited_at; want Stuck with wantReason \"lym drift amend <slug> --restore\" and \"lym loom resume\"; its check runs Amend with Restore at a blocked Drift-Await and expects the next Call to be Done. The table's loop fails any reason holding \"decision halt\", so give the row a field, such as wantForParent, and assert that the prefix is present exactly when the field is set; every existing row keeps its assertion. Unverified: that the changed loop assertion still fails when an existing row gains the prefix; check it by breaking the code once."
  - id: F2
    severity: MEDIUM
    class: decision
    origin: lens:code-scope
    location: internal/driftengine/amend.go#restoreFailed
    summary: "The board entry's own test cannot pass as written, since amend --restore after a pass that recovered by itself is refused with nothing to restore, and no entry or ruling allows the difference"
    fix: "Leave the code in place and defer the finding to the run's parent. The parent chooses between two: accept that the pass, amend --restore and Defer are each tested from a stopped write of their own, as the committed rows do; or have --restore succeed at Drift-Await when nothing differs, which contradicts the subtest \"restore with nothing failed is refused\" in internal/driftengine/amend_test.go and the help text in internal/driftcli/amend.go. The first is the sounder choice. It needs a ruling, because the entry asks the run to add that test and make it pass."
  - id: F3
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: internal/driftengine/amend.go#restoreFailed
    summary: "At a blocked Drift-Await with nothing to restore, the refusal offers --entries, which that row does not admit"
    fix: "In restoreFailed's last refusal, end the text at \"way forward: lym loom status shows the halt's own ways forward\" and delete \", such as --entries <file> for a change the expectation does not cover\". The subtest \"restore with nothing failed is refused\" asserts only \"nothing to restore\" and \"lym loom status\", so it needs no change."
  - id: F4
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: internal/driftengine/verifywindow.go#recordGuardHalt
    summary: "Four doc comments still say nothing is written over records that differ from their commit, but a stopped write differs from its commit and is now dropped and written over"
    fix: "Reword the condition to records with a mismatch in four doc comments of package driftengine. In verifywindow.go: ReopenJudgeWindow (\"over records that differ from their commit it sets nothing aside\") and recordGuardHalt (\"Over records that differ from their commit it writes nothing\"). In verify.go: recordJudgeEnded (the same sentence as recordGuardHalt). In amend.go: Amend (\"or is committed over records that differ from their commit\"). For example: \"Over records with a mismatch it writes nothing, since the guard names that edit itself.\" Change no code."
  - id: F5
    severity: NIT
    class: design
    origin: lens:code-correctness
    location: internal/driftengine/recordsguard.go#WriteRecords
    summary: "A failed removal of the staged copies after the commit is returned as a failed write, so a retried amend --entries records its amendment twice"
    fix: "In WriteRecords, end with the commit: replace the last `if err := commitRecords(...)` block and `return clearStage(d.Paths)` with `return commitRecords(d, append([]fabriclayout.Trailer{{Key: RecordsTrailerKey, Value: digest}}, extra...))`. The next write already clears the stage first, and copies left after a commit equal the committed files, so a later hand edit still reads as a mismatch. Reword the comment of Paths.RecordsStageDir in internal/driftengine/paths.go to say that it holds the copies of the latest records write."
---

The recovery of a stopped write itself holds.
I walked a stop after each step of `WriteRecords` and of `dropStoppedWrite`: each state reads as clean or `Interrupted`, and the next write goes on.
A file that is neither its committed nor its staged copy stays a `Mismatch`, so no hand edit is dropped silently.
The verdict rests on F1: the other half of the entry, a way out that works at `Drift-Await`, is not reached in production.

`lym gate test` was green at tier0 and the guard tests, with no failure.
It ran no other test above tier0.

### [BLOCKING] A records mismatch at Drift-Await fails the run instead of blocking it

**Location:** internal/driftengine/await.go#await

**Issue:** `await` never looks at `records.Mismatch`.
It reaches `WriteRecords`, whose refusal comes back as a producer error.
`internal/shedengine/run.go` stores such an error as `StateFailed` (the `armFailedCall` case).
`admitAmend` admits a request only at `StateBlocked`, so `lym drift amend <slug> --restore` is refused with "wait for the row's halt".
`Defer` also needs a blocked run, and `lym loom resume` calls the row again and fails the same way.

Two states reach this: a hand edit of the records, and a stopped write whose staged copies are gone, such as after a cleaned `.lym` or on another machine.
The change description says `amend --restore` clears the second, and the commit message says the refusal "names a step that works"; neither holds.
This is the complaint of the board entry, still open for these states.
The tests miss it because they pass a made-up blocked status to `Amend`.
`Drift-Expect` and `Drift-Verify` avoid it by returning a Stuck on a mismatch.

### [MEDIUM] The entry's test does not pass as written

**Location:** internal/driftengine/amend.go#restoreFailed

**Issue:** The entry says "The fix's run adds this test first, sees it fail as below, and then makes it pass."
That test calls `Amend` with `Restore` after a pass that went through, and wants nil.
With the diff, that pass has already dropped the stopped write, so `restoreFailed` finds nothing and refuses.
I traced this by reading and did not run the test.
The change description states the difference, but the record holds no entry or ruling on it.

### [LOW] The nothing-to-restore refusal names a form the row refuses

**Location:** internal/driftengine/amend.go#restoreFailed

**Issue:** The refusal gives `--entries <file>` as an example of a way forward.
`admitAmend` refuses that form at `Drift-Await` and `Drift-Expect`.
The diff makes the text reachable at `Drift-Await`, for example at a halt over a failed capture.

### [LOW] Comments still describe the old guard

**Location:** internal/driftengine/verifywindow.go#recordGuardHalt

**Issue:** The comments of `ReopenJudgeWindow`, `recordGuardHalt`, `recordJudgeEnded` and `Amend` say that records differing from their commit are not written over.
Their code tests `Mismatch`, which no longer covers a stopped write.
The reason two of them give, that the guard names the edit itself, is also untrue for a stopped write, since `lymWrittenRecords` now exempts it.

### [NIT] A cleanup failure is reported as a failed write

**Location:** internal/driftengine/recordsguard.go#WriteRecords

**Issue:** `WriteRecords` returns the error of the last `clearStage` after its commit has landed.
A caller then takes a recorded write for a failed one: a retried `--entries` is recorded twice, and `--accept` skips its snapshot write.
It needs the removal of a directory lym just wrote to fail, so it is unlikely.

## Rejected

- A second stop between the restore and the commit of `dropStoppedWrite` can leave HEAD holding the stopped bytes with no trailer (lens code-correctness, NIT). Harm needs a later write of exactly the same bytes, and the rows that commit the whole drift directory write time-stamped values, so no production path completes it.
- The staged copies lie only under `.lym`, against the entry's "commit first" and `PATTERN-lym-files`. The wording is advice, and a lost cache falls back to the refusal that stood before the diff. The way out of that refusal is F1.
- The test store always commits, while the real seam commits nothing when the files equal HEAD. The real seam returns no error then, and the older trailer commit still matches, so the comment in `dropStoppedWrite` is true and no wrong behaviour is hidden.
- No test stops during the recovery itself. Such a stop leaves the same states as a first stop between the two files, which `DriftAwaitAfterAStoppedWrite` covers.
- `Defer` at a capture halt of `Drift-Baseline` or `Dependency-Await` names `--restore` over a mismatch, which those rows do not admit. The entry names `Drift-Await` alone, and the diff does not change that path.
