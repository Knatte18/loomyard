---
verdict: APPROVED
findings:
  - id: F1
    severity: LOW
    class: consistency
    location: internal/verifytree/verify_integration_test.go:30
    summary: The commit message of b582a54aa claims the test repositories are built with fewer git processes but gives no before and after figures
    fix: "Do not amend. Add an empty commit (git commit --allow-empty) whose message gives the figures: each newScratch call started two `git config` processes before the change and starts none after it, since gitkit.WriteFixtureGitConfig appends to the config file directly. Change no code."
    origin: lens:code-affected-set
  - id: F2
    severity: NIT
    class: consistency
    location: internal/verifytree/doc.go:37
    summary: The package doc and the RemovePass comment say a passing rerun of the whole command recorded the tree, which is no longer so when that run ends with a dirty worktree
    fix: "In internal/verifytree/doc.go lines 37-38, write \"When that rerun was the whole command, its pass can have recorded the tree;\" and keep the next line, which asks for RemovePass. In internal/verifytree/verify.go line 316, on RemovePass, replace \"that pass recorded the tree as verified.\" with \"that pass can have recorded the tree as verified.\""
    origin: lens:code-affected-set
---

The diff makes the change the decision record asks for.
`runAndRecord` now records a pass only when HEAD still names the starting tree and commit and `DirtyPaths` is empty, through `cleanAt`.
Judged by reading, the extended Scenario subtest fails without the fix:
the first run records, and the call on the restored commit answers skipped instead of failed.
The subtests after it start from a clean tree with no record, as they expect.

`lym gate test` ran once with the diff scope and passed (tier0, plus the tier0 and tier1 guard tests).
It ran no tier1 test of `internal/verifytree`, so the changed subtest was not run in this round.

Observations that are no findings:

- The call during which the tree was edited still returns `StatusPassed`, so its own gate passes although the command may have read the edit.
  The decision record asks only that no record be written, and the later call on the clean commit then runs again.
- `PATTERN-gate-slot` says a pass on the line `gateslot.UncarriedPassLine` renders is never recorded, and a search of `internal/` found no such name.
  This predates the diff.

### [LOW] Improvement claim in the commit message carries no figures

**Location:** `internal/verifytree/verify_integration_test.go:30`

**Issue:** The commit subject says the test repositories are built "with fewer git processes".
The rubric asks for before and after figures with such a claim.
The code supports the claim: two `git config` calls became one `WriteFixtureGitConfig` call, which starts no process.

### [NIT] Docs still say a passing rerun recorded the tree

**Location:** `internal/verifytree/doc.go:37`

**Issue:** A passing rerun that leaves the worktree dirty now records nothing.
Behaviour is unaffected, since `RemovePass` does nothing when the record holds no entry of the command.

## Rejected

- The `Bound:` line in `doc.go` omits ignored paths and index flags: the check before the run does not see them either, and the decision record asks for the same read after the run.
- A verify command that leaves the worktree dirty is never recorded and so never skipped: the next `Verify` refuses a dirty tree before it reads the record, as it did before.
- `newScratch` and `commandEnv` are unrequested scope: the first offsets the added `git status`, and the second keeps the changed `runAndRecord` from growing.
