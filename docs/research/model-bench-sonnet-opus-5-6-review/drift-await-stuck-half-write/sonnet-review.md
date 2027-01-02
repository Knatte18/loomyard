---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: scope
    origin: lens:code-scope
    location: internal/driftengine/amend.go#restoreFailed
    summary: "The decision record's test is not added and would still fail, because amend --restore at a blocked Drift-Await is refused once the next pass has dropped the stopped write"
    fix: "In Amend (internal/driftengine/amend.go), when req.Restore is set, st.Status.CurrentProducer is captureRowAwait and restoreFailed finds nothing to restore, return nil without recording an amendment or committing. Keep the refusal at every other row, since the TestAmend case 'restore with nothing failed is refused' asserts it. Have restoreFailed signal that case with a sentinel error or a boolean, and update the Amend docstring and the Restore paragraph in doc.go to match. Then add the record's sequence as a row of TestDriftAwait in internal/driftengine/await_test.go (tier0), not as a new top-level function: interrupted pass, Done pass, Amend with Restore at a blocked Drift-Await returning nil, Defer returning nil."
  - id: F2
    severity: BLOCKING
    class: design
    origin: handler
    location: internal/gatecli/farmchoice_test.go:640
    summary: "lym gate test fails TestPlacement/ALeaseADrainingListenerWithdrewIsAskedForAgainOnceTheListenerIsBack in internal/gatecli, which the diff does not touch"
    fix: "site not found — the fixer must find why the second lease request of this row is never made: the run made [1 0] requests instead of [2 0] and printed 'tier1 ran nothing on the peer septim: read the commit of <temp dir>: gitrepo: open go-git handle at <temp dir>: repository does not exist'. The message comes from worktreeTree.Identity in internal/gatecli/farmattempt.go:133. Read how the withdrawnByADrain arrangement and the tree it gives placeRun can reach that call, and make the row independent of timing or give it the tree it needs. Unverified: whether the failure repeats, and whether it also occurs without this diff."
  - id: F3
    severity: MEDIUM
    class: design
    origin: handler
    location: internal/driftengine/commitstore_test.go:83
    summary: "No test fails if dropStoppedWrite stops committing, since the fake records store commits even when nothing changed and so cannot show the lost trailer the commit guards against"
    fix: "In commitStore.commit (internal/driftengine/commitstore_test.go), add no commit and return nil when the committed paths equal the previous commit's tree, as gitrepo's StageAndCommit does. Add a row to TestRecords in internal/driftengine/recordsguard_test.go (tier0): write once, stop a second write with killedBeforeCommit using a deterministic change such as Unsealed = true, commit the two record paths through the store with no trailers (what Drift-Await's directory commit does), run the same write again, and assert ReadRecords reports no Mismatch. Unverified: that no existing test counts a commit of unchanged content; run lym gate test ./internal/driftengine after the change."
  - id: F4
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: internal/driftengine/doc.go:253
    summary: "Docs and comments still say any difference from the records commit blocks a write, but WriteRecords now drops a stopped write and goes on"
    fix: "Say that only a Mismatch, a difference that no stopped write explains, blocks or skips the write, at: internal/driftengine/doc.go lines 53, 253-254 and 332; internal/driftengine/verifywindow.go in the ErrRecordsDiffer comment (178-179) and the ReopenJudgeWindow (185) and recordGuardHalt (210) docstrings; and internal/driftengine/verify.go:1012, the recordJudgeEnded docstring. Keep each docstring free of other symbol names."
  - id: F5
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/driftengine/amend.go:228
    summary: "At Drift-Await and Drift-Expect the nothing-to-restore refusal names --entries, which admitAmend refuses at those rows"
    fix: "Pass the run's row to restoreFailed (internal/driftengine/amend.go). At captureRowAwait and expectRow, end the refusal at 'way forward: lym loom status shows the halt's own ways forward' and leave out the --entries clause. If F1 is applied first, only expectRow reaches the refusal of these two. The existing assertion in amend_test.go:267 checks only 'nothing to restore' and 'lym loom status', so it still holds."
  - id: F6
    severity: LOW
    class: decision
    origin: lens:code-correctness
    location: internal/driftengine/recordsstage.go:100
    summary: "A kill between the restore and the commit in dropStoppedWrite, after HEAD took the stopped bytes without a trailer, can still end in a false Mismatch"
    fix: "Choose one. Accept the gap: it needs a failed records commit whose bytes the directory commit then took, a second kill inside the recovery, and a next write with exactly those bytes, and amend --restore gets out of it. Or build what is missing: a records commit that lands with its trailer even when the tree equals HEAD, which the fabric seam CommitAnchoredPathsWithTrailers does not offer today (StageAndCommit returns without committing)."
---

The verdict is BLOCKING.
The staged copies do separate a stopped write from a hand edit:
a stop during staging, between the two published files or before the commit reads as clean or `Interrupted`, and the next write goes on.
A hand edit, also one over a stopped write, still reads as `Mismatch`.
The remaining problems are the record's own test, one failing test in the gate run, and the items below.

`lym gate test` ran once over the diff scope.
Tier0 failed with the one test of F2; the guard tests it ran passed, and tier0 skipped the guards whose watch patterns match no changed file.
No other tier ran.

### [BLOCKING] The record's test is not added and would still fail

**Location:** `internal/driftengine/amend.go#restoreFailed`

**Issue:** The decision record says "The fix's run adds this test first, sees it fail as below, and then makes it pass."
Its test runs an interrupted pass, then a `Done` pass, then `amend --restore` at a blocked `Drift-Await` expecting nil.
The `Done` pass leaves the records clean and no seal exists, so `restoreFailed` refuses with "found nothing to restore".
The diff tests the pass, `defer` and the restore each from a stopped write of its own instead.
No ruling or `Added after Discussion` entry allows that.

### [BLOCKING] A placement test fails in the gate run

**Location:** `internal/gatecli/farmchoice_test.go:640`

**Issue:** `TestPlacement/ALeaseADrainingListenerWithdrewIsAskedForAgainOnceTheListenerIsBack` made one lease request where it wants two.
It ran on the farm machine, and its output reports that a temp directory is not a repository.
The diff touches nothing in `internal/gatecli`, and `driftengine` is only a dependency of it, so the failure looks unrelated to this change.
I did not rerun it, so I have not established whether it is flaky.
It is raised because a first round reports every failing test.

### [MEDIUM] The recovery commit has no test that would catch its removal

**Location:** `internal/driftengine/commitstore_test.go:83`

**Issue:** `dropStoppedWrite` commits the restored files so that a later write of the stopped bytes still has something to commit.
The fake store commits every call, while git commits nothing for an unchanged tree.
A regression here leaves the run halted on a false `Mismatch`.

### [LOW] Texts still describe any difference as blocking

**Location:** `internal/driftengine/doc.go:253`

**Issue:** `Interrupted` records differ from their commit, and every write now drops the stopped write instead of refusing.
The package doc and the comments named in the fix still say the opposite, and line 53 contradicts the lines the diff added below it.

### [LOW] The refusal names a form the row rejects

**Location:** `internal/driftengine/amend.go:228`

**Issue:** The refusal suggests `--entries <file>`, and at `Drift-Await` or `Drift-Expect` only `--restore` is admitted.
The diff makes this reachable at `Drift-Await`, where it is the ordinary outcome after a pass has recovered.

### [LOW] A second stop in the recovery can leave a false Mismatch

**Location:** `internal/driftengine/recordsstage.go:100`

**Issue:** After that kill the disk matches the newest trailer, so nothing recommits, while HEAD holds the stopped bytes.
A write without a timestamp, such as `Unsealed`, that produces those bytes commits nothing and then clears the stage.

## Rejected

- Two writers at once can drop each other's write (lens:code-correctness): the parent's verbs are admitted only at a halt and rows write only while running, and no lock spanned the write before either.
- A failing final `clearStage` reports an error for a committed write (lens:code-correctness): removing the cache directory failing is a real fault to surface, and a leftover copy is harmless to reads.
- The staged copies live only under `.lym` (handler): they are a cache, and without them a stopped write behaves as before the change, with `amend --restore` as the way out.
