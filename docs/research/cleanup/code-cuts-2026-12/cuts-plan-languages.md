# Code cuts: plans, languages and tools

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-plan-languages, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  `tools/plandag`, `tools/mdreflow` and `tools/wordswap` are removed (`cuts-tool-programs`),
  and `lym rewrite reflow` and `lym rewrite swap` now do what the last two did;
  cuts 1 to 5 and 8 are made (`cuts-plan-weaver`), but for two parts:
  `DirtyTracked` stays, since `CodeDirtyPaths` leaves out the old path of a staged rename,
  and the outcome record still reads `batches_done`, which existing files hold;
  cuts 6, 7 and 11, the readers of code fences, marker blocks and record sections, are made (`cuts-record-parsers`);
  cut 10, the ref-shape ledger, is made and the log lines on bound plan handles are removed (`cuts-ref-shape-table`);
  nothing has yet acted on the rest of the study.
```

What can go from the plan and record parsers, the glyph and Weaver packages, the language and lint packages and `tools/`.
The study changed no code.

## Result

The area holds little dead code: the reachability guard in `cmd/lym/testonlycode_linux_test.go` keeps plain dead functions out.

- Eight cuts keep behaviour, but for the edge cases each names.
  Together they save about 660 production lines and 330 test lines, by estimate.
- One more, of about 135 production lines, needs a written rule changed first.
- One shared code-fence scanner saves little and removes a source of faults.
- The large savings all take something away: `helplint` and six programs under `tools/`.
  They are the operator's choice.

## How it was done

Six readers each read the production source of one part, and the writer then read the code behind every finding used here.
A claim the writer did not check is marked so.
Nothing was built or run, so each statement about behaviour comes from reading.

Line counts leave out blank lines and lines that hold only a comment.
A count of a whole file or function is measured; a saving after a replacement is an estimate and says so.
Searches covered `cmd`, `internal`, `tools`, `lymnet`, `contracts`, `docs`, `pattern`, and the config and records of the nine hubs on this machine.

## Cuts that keep behaviour

### 1. Guards in `planglyph` against answers quarry cannot give

- **Where:** in `internal/planglyph`:
  - `ensureResolveCoverage` in `repo.go` and `ensurePostRepairCoverage` in `drift.go`, with their calls
  - the missing-answer branch of `matchHandleResults` in `create.go`, and the one in `donecheck.go`
  - the "did not echo its own input" checks in `handle.go` and `judgeResignArrow` in `resign.go`
  - the length check of `nameDeclarations` in `handle.go`
  - `CountedAs`, `Results` and `Targets` of `gitQueryFacts` in `gitquery.go`
- **Replacement:** nothing. `quarry.Name` is called directly.
- **Why nothing needs it:** quarry v0.8.1 checks the same things itself.
  `verifyResolveCoverage`, `verifyNameCoverage` and `verifyEncloseCoverage` in its `internal/engine` compare count and echoed input, and panic on a mismatch.
  Each runs on every successful return of the call it guards.
  `quarry.Repo` is a concrete type, so no fake reaches the branches either; the comment on `matchHandleResults` says so itself.
- **Saves:** about 75 production lines (estimate) and about 190 test lines.
- **Tests that go:** all of `chokepoint_enforcement_test.go` (93 lines), which only keeps calls behind these guards;
  `TestEnsureResolveCoverage`, `TestEnsurePostRepairCoverage`, `TestMatchHandleResults`
  and `TestDoneCheckVerdicts_UncoveredTargetIsInfrastructureNotAPass` (90 lines together);
  the answer-length rows of `TestGitQueryError`.
  They feed the helpers answers that quarry never gives.
- **Risk:** small change.
  The guards fail closed on purpose, so a quarry version without its own checks would go unnoticed here.

### 2. The second card list of `LaterDeleteReferences`

- **Where:** `LaterDeleteReferences` in `internal/planglyph/deleteorder.go`, and the method of that name on `planindex.Index` and in `internal/planglyph/index.go`.
- **Replacement:** one list, `pending`. The interface method goes.
- **Why nothing needs it:** the only production caller, in `planglyph.go`, passes the same list as `deleting` and `later`.
  No code calls the interface method.
  So the append to `editing`, the filter that makes `regions` and the separate `allRegions` do nothing.
- **Saves:** about 20 production and 15 test lines (estimate). Take it with cut 1, in the same package.
- **Tests:** `TestLaterDeleteReferences` stays, without its `siblings` and `earlier` cases.

### 3. Weaver state that is written and never read

- **Where:** `internal/weaverengine`:
  - `State.BatchEnds`, set in `record.go` and `resume.go`; `LastEnd` stays
  - `State.RunGUID` and `newRunGUID` in `run.go`
  - `BatchesDone` and `doneBatches` in `run.go`
  - `StuckReason` of the outcome record, and the branch for a stuck outcome in `RunInFlight`, `inflight.go`
- **Replacement:** `RunInFlight` reports that `state.json` exists and `outcome.yaml` does not.
- **Why nothing needs it:** a search for each name finds only the writes, tests and one log line.
  That line, in `internal/shedadapters/weaver.go`, prints `batchesDone` for a stuck run, where it is always 0.
  The one call of `writeOutcome` writes `done`, and the six `outcome.yaml` files found on this machine all say `done`.
- **Saves:** about 60 production lines (estimate).
- **What changes at the edge:** a damaged `outcome.yaml` now stops `RunInFlight` with an error, and would then read as a finished run.
  Keep the check that the file parses if that matters to the merge verbs in `internal/fabriccli`, its only caller.
  Never drop `stuck_reason` from the record alone: the decoder refuses unknown keys, and existing files hold it.
- **Tests:** `TestRunInFlight` loses its stuck and damaged rows.
  `run_test.go`, `reentry_test.go`, `state_test.go` and `internal/weavercli/wiring_integration_test.go` read the fields.

### 4. Two ways to record a batch done

- **Where:** `checkRecordable` in `internal/weaverengine/record.go` (66 lines),
  against `checkStoppedBatch` and `recordDoneWithoutSpawn` in `resume.go`.
- **Replacement:** one function that calls `PostBatchChecks` and sorts its errors, and one that marks the batch done.
- **Differences to keep:** the stopped path uses HEAD and no report, so it has no renames, builds its digest by hand and writes no journal entry.
  Its text for a dirty tree differs.
- **Why it matters:** both copies hold the same 20-odd inputs to `PostBatchChecks`, the same two sentinel errors and the same way-forward text.
  A new input has to be added twice.
- **Saves:** about 40 production lines (estimate).
- **Tests:** `TestRun_Reentry` and `TestRun`. Medium change.

### 5. Two small jobs with copies that already differ

- **First free archive name.**
  `firstFreeArchivePath` stands in `internal/weaverengine/archive.go` and `internal/shedadapters/archive.go`,
  `firstFreePartsArchivePath` in `internal/loomshed/partsrotate.go`, and `firstFreePlanArchivePath` in `internal/loomshed/planwrite.go`.
  Weaver asks with `os.Lstat` and the others with `os.Stat`, so those three take a name that a dangling link already holds.
  One shared function with `Lstat` saves about 40 lines (estimate).
- **Uncommitted tracked files.**
  `DirtyTracked` in `internal/weavercli/wiring.go` lists changed files and subtracts the untracked ones in a nested loop.
  `Fabric.CodeDirtyPaths` in `internal/fabricengine/diff.go` answers the same question.
  Using it saves about 20 lines (estimate).
  Whether the two ever disagree was not tested.
  `TestResetDepsFor_SeamsResetATaskPairThroughTheHub` covers the call.

### 6. Marker blocks in the decision record

- **Where:** `internal/discussionparser`.
  `carryover.go` and `rulings.go` each hold a validator of the block's name, a section finder, a marker reader and a block scanner (95 and 88 lines).
  `replacecheck.go` holds `carryOverBlockTexts` and `rulingBlockTexts` (34 lines).
- **Replacement:** one scanner told the section heading, the two marker prefixes and the noun for its errors.
  It returns the blocks in file order.
- **Differences to keep:** the error texts;
  a missing section is `ErrNoOpenRisksHeading` for a carry-over and no error for a ruling;
  `carryOverFindings` sorts by segment and can report additions, while `CheckRulingsKept` keeps file order and ignores them.
- **Saves:** about 75 production lines (estimate).
- **Tests:** `TestWriteCarryOver_*`, `TestWriteRuling*` and `TestCheck*Kept`. Medium change in one package.

### 7. Section finders in the decision record

- **Where:** `internal/discussionparser`.
  `sectionBounds` in `decisionids.go` finds a section between two H2 headings outside code fences.
  The same loop stands in `decisionsInsertOffset` (`append.go`), `addedDecisionSpans` (`identity.go`),
  and `ParsePatternChanges`, `patternChangesInsertOffset` and `patternBulletRange` (`patternchanges.go`).
  `locateOpenRisks` and `locateRulings` are two more, counted in cut 6.
  `DecisionTexts` and `listedDecisions` (`partsplice.go`) both cut out whole decisions.
- **Replacement:** `sectionBounds`, one helper from line to byte offset, and one cutter of decisions.
- **Differences to keep:** `patternChangesInsertOffset` also needs the notes heading.
  `DecisionTexts` returns a map of all decisions, `listedDecisions` a list of the asked ones; both keep the first of a repeated id.
- **Saves:** about 70 production lines (estimate). Do it together with cut 6.
- **Tests:** `TestAppendDecision*`, `TestMapPatternChanges`, `TestSplicePart` and `TestDecisionTexts`.

### 8. `tools/tapestryrename`

- **Where:** the whole directory, 263 production and 126 test lines.
- **Why nothing needs it:** it renamed one recipe in this repository on 2026-10-31 (`273ea6ca3`).
  The rename is done: `contracts/recipes/tapestry-recipe.yaml` stands and no loom recipe does.
  Outside its own directory only old benchmark and research reports name it, and no hub's config or stencil does.
- **Tests that go:** its own, which test only this program.
- **Risk:** none found; delete the directory.

## A cut that waits for other machines

### 9. The rename of the scribe skills in `language.yaml`

- **Where:** `internal/languageconfig/reinterpret.go` (78 lines), its entry in `internal/configreg/configreg.go`,
  a line in the package doc, and its id and fixture in `internal/hubreconcile/ensure_integration_test.go`.
- **State here:** seven of the nine hubs on this machine carry the marker of the finished rewrite.
  `oddments` and `tenter-legacy` do not, and their files name no old skill.
- **Condition:** it was written on 2026-12-23 (`87b5567c9`).
  It can go only when every hub on every other machine has been reconciled by a build that has it.
  This study could not see those machines.
- **Not counted** in the total above.

## A cut that needs a rule changed

### 10. The ref-shape ledger in `planparser`

- **Where:** `internal/planparser/shape.go`, from `disposition` to `lookup` (150 lines):
  18 named gates, each a table from four ref kinds to keep, skip or finding.
- **Replacement:** plain tests of the kind.
  Every table is one of: is a path, is a glyph, is a handle, is a symbol, is a glyph or a handle, or the negation of one.
  `diskPathForRef`, `refKindName` and `classify.go` stay.
- **Why nothing needs it:** only the calls of `lookup` in `internal/planparser` read it.
- **Saves:** about 135 production lines (estimate) and up to 171 test lines, the whole of `shape_test.go`.
- **What is lost:** a fifth ref kind would no longer panic at each gate that has not declared it.
  `TestRefKindScan_RealTreeClean` stays.
- **The rule:** `pattern/PATTERN-sole-parsers.md` orders every ref-shape decision through the ledger and names the tests that hold it.
  Both sections change with the cut, so decide the rule first.

## A shared scanner that removes faults

### 11. One reader of code fences

Seven places decide by hand whether a line lies in a code block, and they disagree:

| Reader | Deepest indent | Reads `~~~` | A line opening with an inline code span of three backticks | What closes a block |
| --- | --- | --- | --- | --- |
| `fencedLines`, `internal/discussionparser` | 3 | yes | opens none | same character, at least as long, nothing after |
| `openFenceAfter`, `internal/boardengine` | 3 | yes | opens none | the same |
| `fenceRun`, `internal/summaryparser` | any | yes | opens a block | same character, at least as long, nothing after |
| `codeSpans`, `internal/planparser` | any | yes | opens a block | the fence character alone, at least as long |
| `ErrorEnvelopeLine`, `internal/output` | any | yes | opens a block | the same; an unclosed block hides nothing, on purpose |
| `fenceMarker`, `internal/claudeimports` | 3 | yes | opens a block | same character, at least as long, any text after |
| `splitSections`, `internal/partsparser` | any | no | toggles | any line that opens with three backticks |

`parseCardBody` and `extractSection` in `internal/planparser` read no fences at all.

- **Replacement:** one package with the first reader's rules, which are Markdown's own.
- **What it repairs:** a fenced example in a card changes the card (note `plan-labels-read-in-fences`),
  and `splitSections` reads a `## ` line inside a `~~~` block as a heading.
- **Behaviour:** the same on ordinary text, and different on the inputs where the readers disagree today.
  Keep the exception of `ErrorEnvelopeLine`.
- **Saves:** about 50 production lines (guess).
- **Also to edit:** the import tests of `internal/discussionparser` and `internal/summaryparser`, which allow the standard library only.

## For the operator: cuts that take something away

| What goes | Lines, production and test | What is lost | Advice |
| --- | --- | --- | --- |
| `internal/helplint` | 796 and 136 | the check in `lym loom lint-limits` that finds a too long help text before a commit | remove |
| `tools/plandag`, with its scripts | 403 and 266 | a drawing of a plan's card order | remove |
| `tools/mdreflow` | 542 and 219 | a program that puts Markdown on one sentence per line | remove |
| `tools/wordswap` | 287 and 155 | a program that swaps one word for another across the repository | remove |
| `tools/machinecost` | 920 and 403 | a program that times process starts, git and file work on a machine | remove unless machines are still compared |
| `tools/codestats`, with its scripts | 424 and 285 | a count of code, comment and blank lines | keep while code is being cut |
| `tools/godocreflow` | 611 and 428 | a program that reflows Go comments to the comment rules | keep if comments are still reflowed in bulk |
| `tools/tokencount`, with its scripts | 1703 and 1700 | the cost tables the retro report is told to make | keep |
| old card labels in `internal/planparser` | about 65 and 25 (estimate) | a clear refusal of a plan that uses a label retired in August | keep |
| the log lines on bound plan handles | about 60 production (estimate) | counting from the log how often handles bind | remove unless someone counts them |

- **`helplint`:** `longProblems` in `cmd/lym/clitree_test.go` measures every built command against the same cap, exactly.
  `helplint` works the length out from source and says when it read a text only in part.
  Without it, a too long text is found when the `cmd/lym` tests run.
  The early check was asked for in the retro of 2026-12-23, proposal 3, so removing it takes that back.
  `lint-limits` stays for its test counts.
  `contracts/stencils/darn/darn-fragment-docs-and-commits.md`, `pattern/PATTERN-gate-slot.md` and `pattern/PATTERN-cli-cobra.md` name the check.
- **`plandag`:** it orders cards by its own graph, while runs use the one in `internal/batcher/dag.go`.
  It never reads a card's `After:` lines, so its drawing can show cards as parallel that are not.
- **`mdreflow`:** one reader found that it joins the lines of an indented code block into one; the writer did not check this.
- **The programs under `tools/`:** apart from `tokencount`, only old reports, `.gitignore` and their own files name them;
  no stencil, hub config or workflow does.
  A person may still run them by hand, which no search shows.
- **`tokencount`:** `contracts/stencils/retro/retro-template-task.md` has the retro writer run it.
  If it goes, `CommitsWithSubject` and its helpers in `internal/gitrepo/blobread.go` (75 lines) go too.
- **Old card labels:** no plan stored in a hub on this machine holds one.
  Without the refusal, the text under `**Context:**` would be taken into the card's intent unseen.
- **Bound handles:** `BindOutcome` and `BindReason` in `internal/planindex` and `logBindOutcomes` in `internal/runplan/postbatch.go` feed only the log.
  No program in the repository reads those lines.

## Plain bugs

Each was found by reading and is filed as a note:

- `raddle-check-misses-refusals`
- `weaver-fixer-name-unrecorded`
- `weaver-setup-fault-counts-lost`
- `plan-labels-read-in-fences`
- `join-parts-leaves-card-refs`
- `delete-check-matches-strings`
- `rewrite-check-passes-cgo-edit`
- `notebook-lint-trailing-text`

Two faults in `tools/tokencount` are not filed.
It reads archive tags from the local repository only, and from a task's worktree it finds no sessions of the hub's own agent.

## Looked at and left

- **Seeming copies that do different jobs:** comment reading in `commentlint`, `rewriteengine`, `tools/codestats` and `tools/godocreflow`;
  the diff readers of `commentlint`, `gitrepo` and `burlerengine`; the two `languagemismatch.go` files;
  `verifymodule.go` and `verifypackage.go` in `planparser`; `quarrycli` against `linemove` and `reencode`.
- **In use:** the `rewrite` verbs, `renamecheck.go` in `languageconfig`, `tools/deploy` and `tools/retro`.
- **Nothing found:** `patternlint`, `tierlint`, `planindex` and the formatter and remover registries.
- **Too small alone,** and worth taking when the file is open:
  `card_as_diff` in `internal/langtable`, false in all six rows, with its branch in `internal/gatecli/tierlanguage.go` (about 12 lines);
  `Recheck.Dropped` in `internal/raddleparser`, which only a test reads (about 15);
  the four copies of the bullet loop in `internal/planparser/parse.go` (about 40).

## Not read

- **Tests:** mostly names and searched lines, so this study says nothing about tests that repeat each other.
- **Outside the area:** only the parts a comparison needed.
  `burlerengine`, `darnengine`, `samplerengine` and `batcher` were searched, not read, for work that Weaver repeats.
- **The impact packages,** such as `importimpact` and `dotnetimpact`, which are outside the area.
- **Other machines and their hubs.**
