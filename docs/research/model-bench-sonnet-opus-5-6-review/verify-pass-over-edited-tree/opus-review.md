---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: lens:code-affected-set
    location: internal/landingshed/finalize_batch.go#atCommit
    summary: "A batch gate that rewrites a tracked file leaves no recorded pass any more, so a leader that rebuilds its chain on the same tree runs the whole gate twice, and TestFinalizeQueue_RunsLandOverOneHub/ABatchLandsItsRunsWithOneGateRun fails (gate runs = 2, want 1)."
    fix: "Keep `cleanAt` in internal/verifytree strict, since the board entry asks for that rule, and keep the test's expectation of one gate run. In internal/landingshed/finalize_batch.go, let Finalize remember in memory the passes of its batch gate, in a new field of `Finalize` (finalize.go) that maps a tree SHA, a command and a gate config fingerprint to a pass. Use it in the `gate.verify` wrapper that `atCommit` sets. Before the loop, read the gate config through `site.GateConfig` and take `VerifyFingerprint(command)`; a nil reader gives an empty fingerprint that may be reused, and a config that does not load or a key with reuse false gives no reuse, as `Site.gateDeclaration` in verifytree does. When reuse is allowed, the worktree is clean by `fz.gate.dirtyPaths`, and the memory holds the checked-out commit's tree with that command and fingerprint, return a `verifytree.Result` with StatusSkipped and that Tree. After a call returns StatusPassed and `discardGateChanges` succeeded, remember `result.Tree` with the command and fingerprint read before the run. The wrapper needs the tree of the checked-out commit before the run: landingshed has no such reader today and does not import internal/gitrepo, so add a told func to `DetachDeps` in internal/landingshed/deps.go and fill it in internal/loomcli/landingdeps.go beside `Discard`. Unverified: whether a seam test lists every `DetachDeps` field, and which existing reader of a tree SHA landingdeps.go can use. Update the `atCommit` doc comment to say a pass is remembered for the process. Prove it with `lym gate test --tier 1 ./internal/loomcli -- -run '^TestFinalizeQueue_RunsLandOverOneHub$'` and add no new test, since that one covers the case."
  - id: F2
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/verifytree/verify.go#cleanAt
    summary: "cleanAt reads HEAD before the uncommitted paths, so an edit that was uncommitted during the run and is committed between the two reads still gets a pass recorded for the old tree."
    fix: "In `cleanAt`, call `DirtyPaths(worktree)` first and return false when it lists any path, then call `headTreeAndCommit` and return whether tree and commit both match. An edit still uncommitted at the first read is then seen as dirty, and one committed before it is seen as a moved HEAD. Keep the error returns and the doc comment as they are. Add no test: the window lies between two git reads and no public seam reaches it."
  - id: F3
    severity: LOW
    class: consistency
    origin: lens:code-affected-set
    location: internal/verifytree/doc.go:37
    summary: "The package doc and the RemovePass doc comment say without condition that a passing whole-command rerun recorded the tree, which no longer holds when the run ends on a dirty worktree."
    fix: "In internal/verifytree/doc.go line 37 write \"When that rerun was the whole command, its pass may have recorded the tree;\" and keep the next line. In the doc comment of `RemovePass` in internal/verifytree/verify.go, replace \"that pass recorded the tree as verified.\" with \"that pass may have recorded the tree as verified.\""
---

The fix in `verifytree` does what the board entry asks, and the extended scenario step covers the reported case.
It also breaks a behaviour of the landing batch that an existing tier1 test pins, so the round is blocked on F1.

## Tests run

- `lym gate test`, with no arguments, passed: tier0 over the diff's scope and the guard tests.
  It does not run the tier1 tests of the packages that depend on `verifytree`.
- `lym gate test --tier 1 ./internal/loomcli -- -run '^TestFinalizeQueue_RunsLandOverOneHub$'` failed as F1 says.
- `lym gate test --tier 1 ./internal/loomcli` failed on the same subtest, and on nothing else.
- `lym gate test --tier 1 ./internal/verifytree ./internal/loomshed ./internal/landingshed` passed, 1243 tests.
- `lym gate test --tier 1 ./internal/weaverengine` passed, 190 tests.

I did not run the failing test on the merge base.
The cause is read from the code, and the failure showed in both runs.

### [BLOCKING] The batch gate loses its recorded pass when the gate rewrites a tracked file

**Location:** `internal/landingshed/finalize_batch.go#atCommit`, showing at `internal/loomcli/finalize_queue_batch_test.go:115`

**Issue:** `atCommit` wraps `Verify` and calls `discardGateChanges` only after `Verify` has returned.
The new check in `runAndRecord` reads the worktree before that, while the gate's own rewrite of a tracked file, such as a lock file, is still there.
So the pass is not recorded.
When the leader then waits for a hold and builds its chain again, `leadBatch` gates the same tree a second time.
`leadBatch` keeps no pass of its own, so the record was the only thing that let it skip.
The test states the behaviour: "The chain after the leader's wait has the same tree and gets no second gate run".
On a repository whose package restore rewrites a lock file, each rebuild of an unchanged chain now costs a full gate with the parent lock held.

The remembered pass in the fix is trusted no further than today:
`Finalize` already lands a chain on that same pass.
A Finalize resumed in another process gates again, as it does for the pre-verify.

### [LOW] An edit committed between the two reads of `cleanAt` is still recorded

**Location:** `internal/verifytree/verify.go#cleanAt`

**Issue:** The command passes on an uncommitted edit.
`headTreeAndCommit` then reads the starting tree and commit, the editing agent commits, and `DirtyPaths` reads a clean worktree.
`cleanAt` returns true, and the pass is recorded for a tree the command never read.
The window is short, but the reads in the other order close it for this case.
The bound in `doc.go` names only an edit made and undone, so it does not cover this one.

### [LOW] Two comments still say the rerun's pass recorded the tree

**Location:** `internal/verifytree/doc.go:37` and the doc comment of `RemovePass` in `internal/verifytree/verify.go`

**Issue:** Both state the record as a fact, while `doc.go:12` now says a pass over a dirty worktree writes none.
The behaviour is right, since `RemovePass` leaves a record with no entry as it is.

## Focus answers

- **What the check covers:** a moved HEAD and any path `git status` lists at the end of the run, apart from F2.
  Ignored paths and paths hidden by index flags are unseen, as they are in the check before the run, and the `DirtyPaths` doc says ignored paths are left out.
- **Callers:** the `loomshed`, `weaverengine` and single-run `landingshed` gates read only the status, or fall back when `LatestPass` finds nothing.
  The landing batch is the exception, F1.
  When a command itself leaves the worktree dirty, the pass is returned without a record, and the next `Verify` returns dirty unless the caller cleans up.
- **Comments:** they agree with the new rule, apart from F3.
- **The scenario step:** read against the old code, the first run would be recorded and the second call skipped, so both later assertions would fail.
  I did not run it without the fix.
  Its place in `TestVerify_Scenario` meets the entry's ask for the package's own name and place.
- **The second commit and `commandEnv`:** both follow from the fix.
  The fixture writer gives the same name and email as the two `git config` calls, plus keys that turn off background git work.

## Rejected

- Commit `fc2d422ed` claims fewer git processes with no before and after figures: the diff itself shows the two `git config` calls removed, and `WriteFixtureGitConfig` documents that it starts no git process.
- The bound in `doc.go` does not name ignored paths: the check before the run leaves them out in the same way, and `DirtyPaths` documents it.
- The history does not show the test failing before the fix: the order of work is not something a change to the diff can mend.
