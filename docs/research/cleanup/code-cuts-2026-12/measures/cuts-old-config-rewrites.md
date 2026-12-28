# Measured: config rewrites every hub has run

```yaml
date: 2026-12-28
commit: a33c24480
by: cuts-old-config-rewrites, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-old-config-rewrites | a33c24480, 2b4a7ba0f | 40,279 → 40,032 | 57,619 → 57,595 | 55,401 → 55,374 | 810.5 → 778.5 | 79.9 → 83.3 | 104,508 → 104,276 | none over the limit | `loom lint-limits` 231.1 → 273.9 MB, not shown to come from the cut, see Spread | none | 4.2 to 34.0 | 247 fewer tests and a binary 233 KB smaller, both past their limit. The other reason: 37 config changes that never run again no longer have to be read, kept compiling and tested beside the six that still can. |

## Tests that are gone

268 names are gone and 21 are new.
No name outside the lists below differs.

These tested only a removed rewrite, or a removed carry of one, and need no other test:

- `internal/agentconfig` and `internal/reedengine`: `TestRenameBoardPolicySkill`,
  and the case `RenameBoardPolicySkill` of `TestServerVerbs_TmuxCalls`
- `internal/batcher`: `TestRetireActive`
- `internal/dobbyengine`: `TestReinterpretPerTaskSettings`, `TestReinterpretPerTaskSettings_ToldWorktrees`,
  `TestReinterpretPullRequestModes`, `TestReinterpretPullRequestMergeIn`,
  `TestReinterpretPullRequestMergeIn_UnreadableFileIsFlagged`, `TestReinterpretAutonomyUnattended`,
  `TestFlagTriageBatchCap`, `TestFlagTriageBatchCapEntries`, `TestFlagTriageFilerWait` and `TestFlagProfileTriageBatchCap`
- `internal/driftengine`: `TestDropSkipFileArguments`, `TestDropJudgeAskParentFalse`, `TestDropProfileJudgeAskParentFalse`,
  `TestDropRunSettingsJudgeAskParentFalse` and `TestCarryJudgeAskParentDefault`
- `internal/gateslot`: `TestRetireHardenLiveCopies`, `TestMoveWriterKeysToOwnScope`, `TestAddCommentsLintToBurlerFix`,
  `TestFlagRiskProfileSettings` and `TestFlagRustCratesNarrowing`
- `internal/loomengine`: `TestFlagCodeAutoAccept` and `TestFlagEveryLevelSettings`
- `internal/orchengine`: `TestFlagRemoteControlDefault`
- `internal/runprofile`: `TestReinterpretFlatProfiles`, `TestReinterpretArrasDropped`, `TestReinterpretArrasBlocks`,
  `TestReinterpretArrasBlocks_ShippedTemplateUnchanged` and `TestReinterpretJacquardRenamed`
- `internal/shuttleengine/claudeengine`: `TestFlagRescaledPacingWeights`

`TestDecideHubBaseFile_ProfilesStillLoadAfterARecipesBlocksDrop` of `internal/configsync`
joined a template's new version with the removed rewrites of `profiles.yaml`.
`TestDecideHubBaseFile_SeedOnlyFileFollowsItsTemplate` still covers how that file follows its template.

These have a successor:

- `TestLookup_BeamCarriesThePullRequestModesReinterpretationAfterThePerTaskOne`,
  `TestLookup_GateCarriesTheOwnScopeReinterpretationAfterTheRetiredCopiesOne`
  and `TestLookup_ProfilesMovesTheJacquardBlocksLast` pinned the order of rewrites, most of them removed.
  `TestModules_RowsRegisterTheirReinterpretation` now holds the rows that still register one.
- `TestReinterpretAutonomyOffOn_AfterTheTwoLevelsNotice` is now `TestReinterpretAutonomyOffOn`,
  without the notice that is removed.
- `TestCarryAutonomyUnattended` is now `TestCarryAutonomyLevels`, for the carry that stays.

Rows are gone from these tests, each for removed code:

- `TestReinterpretProfileRenamedValues`, `TestFlagFarmKeys`, `TestFlagTierRules`
  and `TestModules_RowsRegisterTheirReinterpretation`: the removed rewrites
- `TestNamed`, `TestLoadProfiles`, `TestProfileCoefficients`, `TestPrepareRunSettings`, `TestPreflight_BatcherCheck`
  and `TestWire_BatchProfileFaults`: the refusals of retired batcher keys

## Spread

Gate calls:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798467843662280136-398719 | before | a33c24480 | 810.5 | 79.9 | 57,619 | 55,401 | 40,279 | green |
| 1798469053024890117-949852 | after | b628fcca5 | 772.7 | 117.1 | not read | not read | 38,827 | red, void |
| 1798469202460789598-1000452 | after | 2b4a7ba0f | 778.5 | 83.3 | 57,595 | 55,374 | 40,032 | green |

The void call failed `TestSeamInvariants_AllowlistOnly` of `internal/orchengine`, which `2b4a7ba0f` mends:
its import allowlist still held the YAML package that only the removed rewrite used.
The tests of the network module did not start in that call, so its count is lower.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.028 (0.024–0.057) | 0.030 (0.024–0.036) | 41.7 (40.9–42.4) | 44.4 (43.5–45.5) |
| `--help` | 0.026 (0.022–0.043) | 0.024 (0.022–0.033) | 40.8 (40.1–41.8) | 43.7 (42.8–44.9) |
| `board list` | 0.168 (0.147–0.228) | 0.165 (0.144–0.220) | 46.9 (46.2–48.3) | 50.1 (49.0–51.2) |
| `config gate --resolved` | 0.043 (0.037–0.082) | 0.043 (0.035–0.066) | 44.0 (42.9–45.5) | 46.8 (45.3–48.9) |
| `quarry toc internal/gatecli` | 0.865 (0.790–0.945) | 0.860 (0.808–0.911) | 79.4 (75.8–85.2) | 82.5 (77.5–87.2) |
| `loom peers` | 0.217 (0.189–0.276) | 0.215 (0.182–0.263) | 78.1 (75.7–79.8) | 81.5 (80.5–83.0) |
| `loom lint-limits` | 1.084 (0.947–1.537) | 1.076 (0.971–1.505) | 231.1 (206.7–304.1) | 273.9 (210.3–321.2) |
| `fabric status` | 0.098 (0.091–0.118) | 0.096 (0.086–0.114) | 43.0 (42.2–44.3) | 46.2 (45.4–46.9) |

- Every command exited 0 and started as many processes with either build.
- The load was 19.4 to 34.0 during the commands.
- Peak memory rose by about 3 MB in every command but `loom lint-limits`, `version` included.
  In `version`, `--help`, `board list` and `config gate --resolved` that is past the limit of 5 %.
  `cuts-config-loading` and `cuts-launch-wiring` saw the same rise.
  `cuts-config-loading` found it gone when it ran `version` 15 more times with each build.
  That check was not repeated here, and the cause is not known.
- `loom lint-limits` rose by 19 % in the median, but its runs spread over 97 to 111 MB with either build
  and cover nearly the same range.
