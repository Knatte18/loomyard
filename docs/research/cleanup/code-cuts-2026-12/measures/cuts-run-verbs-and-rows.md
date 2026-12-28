# Measured: the foreground run verbs, the rework check, and recipe rows, keys and a record block nobody uses

```yaml
date: 2026-12-28
commit: a33c24480
by: cuts-run-verbs-and-rows, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-run-verbs-and-rows | a33c24480, 5327e5ca9 | 40,279 → 40,158 | 57,626 → 57,564 | 55,402 → 55,344 | 773.1 → 798.2 | 56.6 → 166.6 | 104,508 → 104,411 | none over the limit | `version` 41.3 → 45.0 MB, not from the cut, see Spread | none | 18.6 to 38.1 | 121 fewer tests, all of removed code or covered by another test. No other figure passed its limit because of the cut. The other reason: two run verbs, one flag, one recipe row, nine recipe keys and one record block are gone, and nobody has to keep them working. |

## Tests that are gone

181 names are gone and 60 are new.

### `lym loom run` and `lym shed run`

They tested only the removed verbs, or the loop only those verbs called:

- `TestRunCmd_BusyTreatment` with its 2 cases, `TestRunCmd_PreRunAndPostRunNilOrFilled` with its 4,
  `TestRunCmd_PostRunRunsOnErrorPathBeforeEnvelope` and `TestRunCmd_PreRunErrorSkipsBuildShed`.
- `TestLockedCheck_RefusesUnderTheRunLock/Run` with its 5 cases, and `TestStep_YieldPersistsNothing/Run`.
- `TestCommand/run`, `TestVerbRefusals/Run_SeedMissing`, `TestResolveRunID/run_refuses`,
  `TestVerbUsesLightweightWiring/Run` and `TestVerbsFlow/run_to_done`.
- `TestParity_Scenario/tapestry_run_without_a_status_file` and `batten_run_in_state_done`.

`TestLoomAfterStep` covers what these held:

- `TestLoomPostRun_HaltNotes` cases `FailedRunError`, `OtherRunErrorSkips` and `OutcomeWritesNothing` with its 2 cases.

Renamed, since the step does what the run did, or the verb is no longer one of two:

- `TestLoomPostRun_HaltNotes` and its other 8 names are now `TestLoomAfterStep_HaltNotes`.
- `TestLockedCheck_RefusesUnderTheRunLock/Step` and its 5 cases, and `TestStep_YieldPersistsNothing/Step`,
  now stand one level up.
- `TestInstallPauseGate_HoldsOnlyARunsOwnVerbs/shed_run` is now `shed_step`.
- `TestLoomVerbsOverABadReedPair/run_on_a_never-seeded_pair_refuses_and_writes_nothing` is now `step_on_…`.
- `TestParity_Scenario/lightweight_wiring_lets_status_succeed_when_run_refuses` is now `…_when_step_refuses`.
- `TestStep_BudgetHaltResumeGrantsOneBudget/Reason_fallback_names_the_run_verb` is now `…_names_the_step_verb`.

### `lym loom validate-plan --rework`

They tested only the removed check:

- `TestCheckFirstCard` with its 3 cases, `TestValidateRework` with its 2, and `TestNextReworkCardNumber`.
- `TestIndex_AppendsPlanChecks` cases `rework_told_the_plan's_first_card`, `rework_over_a_test_file_under_Edit`
  and `rework_over_a_test_file_with_no_symbol`.
- `TestValidatePlanCmd` cases `ReworkWithRequireApproved`, `LensReviewWithRework`, `PartWithRework`
  and `ReworkReportsFindingsForFirstCardMismatch`.

Renamed: `TestValidatePlanCmd_Overlay/--overlay_with_--rework_is_refused_before_stdin_is_read`
now pairs `--overlay` with `--require-approved`.

### The `MultiLLM` row

They tested only the removed row:

- `TestMultiLLMEntry_ConstructionFailures` with its 18 cases, `TestMultiLLMEntry_ComposedTable`
  and `TestMultiLLMFixtureRecipe_BuildsAndRunsAgainstFakeSeats`.
- `TestConfigStringMap` with its 5 cases: only the row read a map of strings.
- `TestEveryEntry_Construction/MultiLLM` and `TestBuild_EveryRegisteredEngineBuilds/MultiLLM`:
  the tests make one case for each row.

### Recipe keys no recipe sets

They tested only a removed key:

- `TestClusterExcludesMismatches_Cases` with its 7 cases,
  and `TestShippedRecipeRules/cluster_excludes_agree_with_the_partner's_fan`.
- `TestBouncerEntry_ConstructionFailures` cases `NonBooleanBlockingEscalates` and `UnknownColorSegment`.
- `TestBouncerEntry_ClusterExcludes` cases `TrueRendersExcludeLenses`, `FalseOmitsExcludeLenses`,
  `NonBooleanIsConstructionError`, `MisspelledKeyIsUnrecognised` and `EmptySettingFanKeepsClusterExcludesKey`.
- `TestBouncerEntry_BlockingEscalatesAndColorSegment` cases `color_segment_colors_the_judge`
  and `blocking_escalates_false_auto-accepts`.
- `TestBouncer_AutoAccept/BlockingEscalates_off_leaves_an_open_BLOCKING_entry_to_the_auto-accept`.
- `TestBouncer_ClusterExcludesReachesSeedAndJudgePrompts/Judge_ClusterExcludes=true`.
- `TestBurlerHalfEntries_EnvFallback` cases `RowSetsOverridesEnvValues` and `FractionalTimeoutRejected`, of both halves.
- `TestBurlerReviewEntry_ClusterFan` cases `RecipeClusterFanAloneReachesRoundOne`, `RecipeFixFanAloneIsRecorded`,
  `EmptySettingsYieldToRecipeFans`, `ClusterListBesideRecipeClusterFanNamesBoth` and `FixListBesideRecipeFixFanNamesBoth`.
- `TestBurlerReviewEntry_RubricStencil/BothRubricAndRubricStencilFails`.
- `TestCommandEntry` cases `ZeroTimeout`, `NonIntTimeout` and `Call_HonoursTimeoutS`.
- `TestResolveGateSpec` cases `verify_of_a_row_naming_its_key`, `BadPassOnCap` and `GateKeyNotAString`,
  `TestHardenFixEntry/GateKeyKeyIsRefused`,
  and `TestSimpleEntries_HappyPath` cases `Finalize_takes_gate_key` and `Finalize_refuses_a_non-string_gate_key`.

`TestBouncer_SoftCapRule` covers the hard cap that this case held with the key off:

- `TestBouncer_Escalation_AwaitsWithTheRecordAndLeavesItUntouched/a_design-wrong_finding_at_the_hard_cap_escalates_hard-cap`.

Renamed, since the name held a removed key or a choice that is gone:

- `TestBouncerEntry_ClusterExcludes` and its other 4 cases are now `TestBouncerEntry_ReviewerFanSetting`.
- `TestBouncerEntry_BlockingEscalatesAndColorSegment` and its other 6 cases are now `TestBouncerEntry_SpentBudget`,
  with one new case, `an_open_MEDIUM_entry_auto-accepts`.
- `TestBouncer_AutoAccept` cases that began with `BlockingEscalates` or named it now name the spent budget
  or the open BLOCKING entry.
- `TestBouncer_AutoAccept/an_accept_over_a_decision_finding_at_the_spent_budget_escalates_an_open_BLOCKING_entry_to_the_parent`
  now reaches the same rule over a finding the fixer handed over,
  since a decision finding there now always escalates with cause budget at once.
- `TestBouncer_BlockingEscalatesAnUnreadableLedger` is now `TestBouncer_SpentBudgetEscalatesAnUnreadableLedger`.
- `TestBouncer_ClusterExcludesReachesSeedAndJudgePrompts` and its other 6 cases
  are now `TestBouncer_ClusterFansReachesSeedAndJudgePrompts`.
- `TestBurlerReviewEntry_ClusterFan/NoSettingsAndNoRecipeFansRecordNothing` is now `NoSettingsRecordNothing`.
- `TestBurlerReviewEntry_RubricStencil` cases `NeitherRubricNorRubricStencilFails`,
  `EmptyStencilsDirFailsOnRubricStencilPathOnly` and `EmptySpecsDirFailsOnRubricStencilPathOnly`
  are now `MissingRubricStencilFails`, `EmptyStencilsDirFails` and `EmptySpecsDirFails`.
- `TestCommandEntry/Call_DefaultsTo30Seconds` is now `Call_TimesOutAfter30Seconds`.
- `TestResolveGateSpec/list_order_and_pass-on-cap` is now `list_order`.
- `TestSimpleEntries_HappyPath/Finalize_defaults_to_its_row_name` is now `Finalize_runs_the_gate_key_named_for_its_row`.

### The overlap block of the merge record

They tested only the removed block:

- `TestComputeOverlap` with its 6 cases.
- `TestFinalize_MergeJudgement/an_overlapping_parent_change_lands_with_the_merge_commit_kept`.
  The new case `an_older_version's_merge_record_gives_its_aligned_tip` starts from a record that holds the block.

Renamed: `TestFinalize_MergeJudgement` and its other 3 cases are now `TestFinalize_MergeRecord`.

## What stays, and its use

- `color_segment` on Burler rows: a review and its fix are colored by it.
- `cluster-fan`, `fix-fan` and `rubric` in a profile file: `lym burler run` reads them.
- The pass-on-cap switch of a gate: Go code sets it, such as for a review's own gate, and only the recipe key is gone.
- `ParsePlanFrom`, the parsing of `first_card` and the archiving of a run's record: plan edits and the plan rows use them.
- The `Stub` row: the tests of recipes build it.

## Spread

Gate calls, one on each side:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798467707422335399-358032 | before | a33c24480 | 773.1 | 56.6 | 57,626 | 55,402 | 40,279 | green |
| 1798469820687596904-1318117 | after | 5327e5ca9 | 798.2 | 166.6 | 57,564 | 55,344 | 40,158 | green |

The after call ran `internal/gatecli` and `internal/viewcli` once more, alone, so its log names their tests twice.
The names above come from the lists with each name taken once.
One later commit adds the two run verbs to the list of `TestRemovedVerbs_NamedNowhere`, a test these calls leave out.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.028 (0.026–0.073) | 0.026 (0.023–0.041) | 41.3 (40.2–42.5) | 45.0 (44.4–46.4) |
| `--help` | 0.027 (0.023–0.042) | 0.025 (0.022–0.044) | 40.6 (39.8–41.6) | 44.0 (43.3–44.8) |
| `board list` | 0.179 (0.158–0.289) | 0.181 (0.153–0.259) | 47.2 (46.4–48.2) | 51.1 (49.9–51.5) |
| `config gate --resolved` | 0.045 (0.037–0.069) | 0.043 (0.033–0.060) | 43.7 (42.6–44.6) | 47.0 (46.1–48.2) |
| `quarry toc internal/gatecli` | 0.873 (0.816–0.987) | 0.863 (0.809–0.902) | 79.9 (74.7–84.9) | 83.7 (77.6–85.9) |
| `loom peers` | 0.237 (0.203–0.359) | 0.228 (0.210–0.380) | 78.7 (77.3–80.5) | 82.9 (82.4–84.4) |
| `loom lint-limits` | 1.184 (1.002–1.842) | 1.189 (1.046–1.708) | 255.5 (208.4–294.6) | 261.6 (211.9–308.2) |
| `fabric status` | 0.099 (0.092–0.114) | 0.098 (0.089–0.120) | 42.9 (42.2–43.8) | 46.8 (45.5–48.0) |

- Every command exited 0 and started as many processes with either build.
- No command was left out: the cut changes none of the eight.
- Peak memory rose by 3 to 4 MB in every command but `loom lint-limits`, `version` included,
  and past the limit of 5 % in all of those but `quarry toc`.
  The rise does not come from the cut's code.
  Nine more rounds with a fresh copy of each binary gave `version` 44.8 MB before and 45.5 MB after,
  `config gate --resolved` 46.9 and 47.1 MB, and `loom peers` 81.4 and 82.9 MB.
  The cause is not known; earlier cuts saw the same rise.
