---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    origin: lens:code-affected-set
    location: contracts/stencils/webster/webster-template-master.md:177
    summary: The Master stencil answers every record-batch batch_failed with recover-batch and forbids any reset but report-head, so the secret-file failure's reset to batch-start never runs and the secret stays in the branch history the recovery builds on and pushes.
    fix: "In contracts/stencils/webster/webster-template-master.md, add a rung directly above the generic `record-batch` batch_failed rung at line 177: when `record-batch <NN>` refuses with `{\"batch_failed\": true}` and its way forward opens with `1) lym webster reset --to batch-start --batch <NN>`, run that reset, then run `lym webster recover-batch <NN>` backgrounded and follow the recover-batch rungs; a refusal of the reset ends the run with `outcome: stuck` quoting the refusal. Amend the sentence at line 180, \"Run `reset --to report-head` for a batch at most once, and no other reset\", so it also allows this one `reset --to batch-start` per batch. Unverified: whether a test or a stamped hash pins the stencil's text; run the stencil tests of the package that renders it after the edit."
  - id: F2
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/websterengine/recordbatch.go#RecordBatch
    summary: A batch whose audit carries a correctness finding fails through failOnCorrectness before the secret check runs, and its default way forward, recover-batch, keeps the secret commit; recovery reports never pass through record-batch, so the guard is bypassed.
    fix: "In RecordBatch's `if len(correctness) > 0` branch, once headSHA is resolved and non-empty, call `deps.Geom.git().AddedPaths(deps.Geom.WorktreeRoot, bs.StartSHA, headSHA)` and `deps.SecretPaths.Hits` on the result. When hits exist, pass failOnCorrectness the extra reason `the batch's commits add a secret file: <secretpath.Describe(hits)>` and the same reset-first WayForward that failOnSecretPaths builds; extract that way-forward construction from failOnSecretPaths into one helper both call. Add a row to TestRecordBatch_SecretFileFailsBatch whose fixture also carries a correctness finding and assert the error names the batch-start reset."
  - id: F3
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/websterengine/gitwrap.go#addedPaths
    summary: AddedPaths diffs the start tree against the head tree, so a parent merge-in that webster accepts counts every file the parent added; a parent file matching a pattern, such as a new credentials*.go, fails the batch, and the reset-then-recover way forward loops once the merge is redone.
    fix: "Make addedPaths count only the paths the batch's own non-merge commits add: list the commits with the repository's `CommitsNotIn(head, start)`, skip each merge commit, and union `AddedFilesBetween(<commit's first parent>, <commit>)` over the rest. Unverified: gitrepo has no method returning a commit's parents that I read; add one through readGoGit if none exists. Add a gitrepo_test step with a merge from a side branch that adds a file and assert the merge's file is absent from the result."
  - id: F4
    severity: MEDIUM
    class: design
    origin: lens:code-tests
    location: internal/webstercli/wiring.go:230
    summary: No test catches a break in the wiring that hands fabric.yaml's secret_paths matcher to record-batch; TestRecordBatch_SecretFileFailsBatch sets RecordDeps.SecretPaths directly, so a dropped or misdirected loader silently leaves hub-declared secret files unchecked.
    fix: "Add one row to an existing hub-wired record-batch flow test in internal/webstercli: write `secret_paths: \"*.key\"` to the hub's fabric.yaml, have the batch add `tls/server.key`, and assert record-batch fails naming `tls/server.key (pattern *.key)`. Unverified: which webstercli test drives record-batch through wireHub (verbs_test.go was suggested) and whether its git can report an added path; I did not read it."
  - id: F5
    severity: LOW
    class: consistency
    origin: handler
    location: internal/websterengine/recordbatch.go#failOnSecretPaths
    summary: The doc comment claims the reset to batch-start leaves each secret file on disk untracked, and way-forward step 2 says to delete it, but webster's reset runs git reset --keep, which removes an unmodified file the dropped commit added, so the step names files that are already gone.
    fix: "In failOnSecretPaths, drop the `delete <paths> from the worktree` step so the way forward reads `1) lym webster reset --to batch-start --batch NN; 2) lym webster recover-batch NN`, and rewrite the doc comment's last two sentences to say the reset drops the commits and the files they added. Update the `3) lym webster recover-batch 01` expectation in TestRecordBatch_SecretFileFailsBatch to `2)`, and the matching sentence in internal/websterengine/doc.go that says the way forward deletes the file."
  - id: F6
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/fabricengine/commit.go#refuseSecretPaths
    summary: A secret file already staged as added stays in the index after the agent deletes or moves it as the way forward says, so NewPathsIn's staged query lists it again and the same refusal repeats.
    fix: "Extend the refusal's way forward to `way forward: unstage each named file with git rm --cached -- <path> if it is staged, delete it or move it out of the repository, then commit again`, and add `git rm --cached` handling to the doc comment's refusal paragraph if it names the steps."
  - id: F7
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/secretpath/secretpath.go#Match
    summary: Matching is case-sensitive, so .ENV, ID_RSA, Credentials.json and SECRETS.YML pass the guard, though on the case-insensitive filesystems lym runs on they are the same secret files.
    fix: "In Match, lower-case the target (base name or whole path) and each pattern before calling path.Match, and say in the Matcher doc comment that matching ignores case. Add `UpperCaseEnv` (`.ENV` wants `.env`) and `MixedCaseCredentials` (`Credentials.json` wants `credentials*`) rows to TestMatcher_Match."
  - id: F8
    severity: LOW
    class: consistency
    origin: lens:code-tests
    location: internal/fabricengine/config_test.go:291
    summary: TestLoadSecretPathMatcher's AddedBaseNamePattern, AddedSlashPattern and ShippedPatternStillApplies rows repeat TestMatcher_Match's matching rows instead of pinning what the config adds.
    fix: "Replace the three matching rows and EmptyKeyMatchesNoOrdinaryFile with one row over `secret_paths: \"*.key vault/*\"` that asserts `vault/token` matches `vault/*` (the whitespace split) and `config/.env` matches `.env` (shipped kept beside added); keep MalformedPattern."
  - id: F9
    severity: LOW
    class: consistency
    origin: lens:code-tests
    location: internal/secretpath/secretpath_test.go:173
    summary: TestNew_RefusesMalformedPattern and TestHits_DescribeNamesEachPathAndPattern are narrow tests; the malformed case fits TestMatcher_Match's table, and the rendering is already asserted by TestCommit_SecretPath_RefusedAndCommitsNothing and TestRecordBatch_SecretFileFailsBatch.
    fix: "Add a wantErr field to TestMatcher_Match with a `MalformedAddedPattern` row (added `[unclosed`) asserting New's error names `\"[unclosed\"`, delete TestNew_RefusesMalformedPattern, and delete TestHits_DescribeNamesEachPathAndPattern."
---

### [BLOCKING] Master never runs the secret-file failure's reset

**Location:** `contracts/stencils/webster/webster-template-master.md:177`
**Issue:** The new record-batch failure tells the agent to reset the batch to its start before recovering, because the secret file sits in the branch's history.
Master, the unattended driver that reads the failure, has one rung for `batch_failed`: run `recover-batch` at once, with a plan-edit way forward as its only exception.
Line 180 forbids any reset but `report-head`.
So in an unattended run the batch fails, recovery builds on the commit that holds the secret, and the branch is later pushed with it.
On the webster path, the guard the Goal asks for does not keep the file out of the branch.

### [MEDIUM] The correctness-finding path skips the secret check

**Location:** `internal/websterengine/recordbatch.go#RecordBatch`
**Issue:** `if len(correctness) > 0` returns through `failOnCorrectness` before `failOnSecretPaths` runs.
That failure's way forward defaults to `lym webster recover-batch NN` (`batchfail.go:45-49`), so the secret commit stays in place.
Recovery batches are consumed by `recover-batch`, never by `record-batch`, so no later call checks it.

### [MEDIUM] A parent merge-in counts as the batch's additions

**Location:** `internal/websterengine/gitwrap.go#addedPaths`
**Issue:** `reconcileReportHead` accepts a parent merge-in, but `AddedFilesBetween(StartSHA, head)` diffs whole trees, so a file the parent added counts as added by the batch.
Such a file can be a new `credentials*.go`; the repository already tracks `internal/slackengine/credentials.go`.
A file like that fails the batch.
The reset way forward drops the merge, and redoing the merge brings the file back.

### [MEDIUM] The hub wiring of secret_paths into record-batch is untested

**Location:** `internal/webstercli/wiring.go:230`
**Issue:** The only record-batch test sets `RecordDeps.SecretPaths` itself.
If `wireHub`'s loader is lost or points at the wrong dirs, nothing fails.
Webster would then check the shipped patterns alone, and a hub-declared secret file would land.

### [LOW] The reset-then-delete way forward names files the reset already removed

**Location:** `internal/websterengine/recordbatch.go#failOnSecretPaths`
**Issue:** `lym webster reset` calls `repo.ResetKeep` (`internal/webstercli/reset.go:229`).
A probe in a throwaway repository showed that `git reset --keep` past a commit that added `.env` deletes `.env` from disk.
The doc comment's claim that the file stays on disk untracked is false, and step 2 deletes nothing.

### [LOW] A staged secret file keeps the fabric refusal repeating

**Location:** `internal/fabricengine/commit.go#refuseSecretPaths`
**Issue:** `NewPathsIn` lists staged-added paths from the index.
Deleting or moving the file, as the way forward says, leaves that index entry, so the next commit is refused again.

### [LOW] Secret-file matching is case-sensitive

**Location:** `internal/secretpath/secretpath.go#Match`
**Issue:** `path.Match` compares bytes, so `.ENV` or `Credentials.json` passes.
The focus asked how Match handles case: it does not fold case.

### [LOW] TestLoadSecretPathMatcher repeats the matcher's own table

**Location:** `internal/fabricengine/config_test.go:291`
**Issue:** Three rows assert matching semantics that `TestMatcher_Match` already pins.
The config test's own behaviour is loading the key, splitting it on whitespace and keeping the shipped list.

### [LOW] Narrow secretpath tests that the table test could hold

**Location:** `internal/secretpath/secretpath_test.go:173`
**Issue:** The malformed-pattern refusal is one more row of `TestMatcher_Match`.
The `Describe` rendering is already asserted by both refusal tests.

## Rejected

- `NewPathsIn` reads through the git CLI rather than `readGoGit`: the pinned-method list is the enforced form of `PATTERN-gitrepo-client-boundary`, it already pins CLI local reads such as `IsAncestor`, `CommitsNotIn`, `ConflictedFiles` and `MergeHeadPresent`, and the diff pins the new method.
- `_lym/landing/summary.md` lacks a `## Merge danger` section: its format is `lym loom validate-description`'s mechanical check, which the rubric keeps off this perch.
- `credentials*` refuses ordinary source files such as a new `credentials.go`, and `.env.local` passes: both follow the pattern list the board entry names, so they are no finding against the diff.
- `recover-batch` runs no check of its own: the entry names `record-batch` and fabric's commit verbs only. The bypass this leaves on the correctness path is raised as F2.
