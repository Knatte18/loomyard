# Measured: config and reed options nobody uses

```yaml
date: 2026-12-28
commit: bec6ed766
by: cuts-config-and-reed-options, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-config-and-reed-options | bec6ed766, 55c219b1d | 40,013 → 39,822 | 57,623 → 57,584 | 55,410 → 55,403 | 867.8 → 738.3, not shown to come from the cut, see Spread | 160.9 → 309.8 | 104,268 → 104,165 | none over the limit | `--help` 41.1 → 44.1 MB, not from the cut, see Spread | none | 4.2 to 15.2 | 191 fewer tests and a binary 103 KB smaller, both past their limit. The other reason: one way to write a config key instead of two, and no menu, flag, profile or reed setting left that nothing uses. |

What is removed: `lym config menu`, `lym ide menu`, `--if-absent` and `--unless-name` of `lym reed add`,
`lym config --set` in a checkout without a hub, `tmux_conf` and `window_split` of `reed.yaml`,
and the `cautious` batcher profile with the `cost` grouping.

## Tests that are gone

231 names are gone and 40 are new.
No name outside the lists below differs.

### `lym config menu` and `lym ide menu`

- `TestMenu` and `TestMenuScenario`, and the row "menu rejects an argument before resolving any cwd"
  of `TestCommand_FromNonGitDirectory`: they tested the menus.
- `TestHealthCheck`: only `lym ide menu` called `Board.HealthCheck`, which is removed.
- The two rows "hub-wide write guard: the menu …" of `TestConfigOverRealHub` now run the editor, under names that say so.

### `--if-absent` and `--unless-name`

- `TestClassifyIfAbsent`, `TestValidateIfAbsent`,
  and of `TestStrandVerbs_TmuxCalls` the rows `AddStrandIfAbsentWithoutName`, `AddStrandUnlessUnformableName`
  and the two `AddStrandUnless` rows of `WriteOpsRefuseRetiredAnchor`: they tested the flags.
  `AddStrand` keeps its own rows for an unformable name and a retired anchor.
- `IfAbsentNoOps`, `IfAbsentRelaunchesAShellOnlyPane` and `UnlessHeldNameSkips` of `TestStrandLifecycle_RealTmux`:
  they tested the flags.
- `AddIfAbsentNoName_RejectsBeforeSessionCheck`, `NoOrchAddsAsToday`, `LiveOrchSkipsAndDisturbsNothing`,
  `DormantOrchSkips` and `IfAbsentReopenIsIdempotent` of `TestCLILifecycle_RealTmux`: they tested the flags.
- Renamed: `AddStrandUnlessAdds` to `AddStrandAdds` with its row `NoOrch` to `NoStrand`,
  `IfAbsentStillRequiresCmd` to `RequiresCmd`,
  and `ColdAddWithIfAbsentRelaunchesOnlyTheMatchedStrand` to `ColdAddRelaunchesNoPersistedStrand`.

### `lym config --set` without a hub

- `TestSetValues` with `_Refusals`, `_UnknownKeys`, `_ShapedRefusalRejectsWholeCall` and `_WholeOpenMapKeepsLineComment`:
  they tested the write of a whole file from the template, which is removed.
  `TestSetSparse` covers the write that stays, and gained 11 rows for rules that only the removed tests showed.
  Its row "per-name deeper key is unknown" is now "a per-name map itself and a deeper key under it are unknown".
- Eight rows of `TestSet` in `internal/configengine`: a base file made from the template, a key kept and reported,
  the overlay's base file, a template-equal name left out, and an executable key in a checkout without a hub.
- Two rows of `TestSet` are renamed, since a refused write no longer has a new file to remove:
  "an unknown selector value is refused and creates no file" and "unknown key creates no file".
- "seed-only hub default write into an absent file still scaffolds the template" of `TestSet`:
  the two seed-only modules, `models` and `profiles`, write whole entries by another path, which has its own rows.
- "a standalone worktree's gate set writes its own gate.yaml and runs no sync" of `TestDispatchLayers`
  is now the row on the refusal.
- "a standalone worktree's lens_set list picks each layer it names for its own load" of `TestDispatchLayers`
  now sets the hub's default layer.
- "set on a clean file syncs once and reports nothing preserved" of `TestDispatchSet`:
  the list of preserved keys is gone, and the row "orphan key in a sparse worktree file is kept" covers the write.
  That row had "and left to reconcile to report" in its name.
- "an orphan key planted by --set is reported by reconcile" of `TestConfigReconcileInGitRepo`:
  the subtest on the dry run now asserts that report.

### `tmux_conf` and `window_split`

- `TmuxConfPath`, `TmuxConfBootGuard` and `ServerIdentity` of `TestServerVerbs_TmuxCalls`,
  `BootGuard` and `BootTmuxConf` of `TestServer_RealTmux`, `TmuxConfRelative` of `UpBootValidation`
  and `SourcedFileKey` of `TestJudge`: they tested the sourced file and what guarded a boot against it.
- `WindowSplitInvalid` and `WindowSplitHeightPasses` of `UpBootValidation`,
  `InvalidWindowSplit` of `AddStrandUnformableName`,
  `HeightSplitsTheFirstPaneOfTheGroupWindow` of `JoinGroupWindow`,
  `HeightSplitLaysEveryWindowOutStacked`, `InvalidSplitSkipsEveryLayoutAndNamesTheKey`
  and `UnsetSplitLaysOutSideBySide` of `RelayoutSharedWindows`,
  and `ResizeKeepsAHeightSplitStacked` of `SharedWindowResizeHook`: they tested the setting's other values.
- `argv on linux filters to reed sessions` and `argv on windows lists every session` of `ListSessions`:
  the filter only kept out sessions that a sourced file made.
- The two subtests of `GroupWindowJoin` are one test without subtests, since one split is left.
- Renamed: `WidthSplitsTheFirstPaneOfTheGroupWindow` to `SplitsTheFirstPaneOfTheGroupWindow`,
  `WidthSplitLaysOutSideBySide` to `LaysEveryWindowOutSideBySide`,
  `ResizeKeepsTheConfiguredSplitAndLeavesAZoomedWindowZoomed` to `ResizeKeepsTheEvenLayoutAndLeavesAZoomedWindowZoomed`,
  and `EveryReedSessionOfTheServerIsListed` to `EverySessionOfTheServerIsListed`.

### The `cautious` profile and the `cost` grouping

- `TestCostBatchifier_Limits` and `TestCostBatchifier_OptimalAndFeasible`: they tested the grouping.
  Eight of the rows were on the rule for covering cards, which `dag` shares,
  and are now rows of `TestDAGBatchifier_SeparatesCoveringCards`.
- Renamed in `TestProfileCoefficients`: `templateProfilesShareTheMeasuredWeights`
  to `templateWideStartsAtTheMeasuredContext`,
  and `templateWideDiffersFromCautiousByBudgetAndBatchifier` to `templateWideDiffersFromDagByBudget`.

## Spread

Gate calls:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798471271940218831-1798461 | before | bec6ed766 | 815.8 | 138.4 | not read | not read | 38,808 | red, void |
| 1798471436953443690-1882216 | before | bec6ed766 | 867.8 | 160.9 | 57,623 | 55,410 | 40,013 | green |
| 1798473306816429086-2376033 | after | fa27e6e43 | 668.6 | 619.1 | not read | not read | 38,617 | red, void |
| 1798474105042357706-2529351 | after | 55c219b1d | 738.3 | 309.8 | 57,584 | 55,403 | 39,822 | green |

- Both void calls failed `EachWriterLandsOnOriginBeforeItReturnsAndAnotherMachinesHoldStands`
  of `TestConcurrentWriterFlow` in `internal/boardengine`, which the cut does not touch.
  It fails in some runs and passes in others, before the cut and after it.
- The void after call also failed a row of `TestDispatchSet` that expected the wording of a checkout without a hub,
  which `55c219b1d` mends,
  and `ClosesWhenItsCommandExitsAtOnce` of `TestWindowsAndLayout_RealTmux`.
  That test runs beside another that closes its window on the same server.
  A window is placed after the last one listed, so opening it fails when that last one closes in between.
  The cut does not touch that code.
- The tests of the network module did not start in the void calls, so their counts are lower.
- Gate CPU is 15 % lower between the green calls, but only 9.5 % between the lower call of the before side
  and the higher of the after side.
  The calls differ as much within one side as the limit allows between two, so no effect is claimed.
- The wall time of the after calls is longer because other work kept the farm machine busy.
- The gate ran six packages a second time in the last call, for time or cost.
  The names were therefore compared as a set, without how often each occurs.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.028 (0.022–0.058) | 0.027 (0.022–0.039) | 41.9 (39.9–42.6) | 44.7 (43.3–45.6) |
| `--help` | 0.027 (0.021–0.046) | 0.026 (0.021–0.030) | 41.1 (40.1–41.7) | 44.1 (42.9–44.7) |
| `board list` | 0.121 (0.109–0.165) | 0.125 (0.108–0.172) | 47.2 (46.4–48.0) | 50.2 (49.4–50.9) |
| `config gate --resolved` | 0.043 (0.039–0.056) | 0.041 (0.035–0.051) | 43.8 (42.8–44.6) | 46.6 (45.7–48.1) |
| `quarry toc internal/gatecli` | 0.874 (0.798–0.932) | 0.860 (0.781–0.929) | 79.4 (74.7–83.4) | 82.8 (76.1–86.1) |
| `loom peers` | 1.130 (1.001–1.455) | 1.114 (0.989–1.417) | 109.3 (108.5–110.3) | 112.1 (111.6–113.7) |
| `loom lint-limits` | 1.512 (1.332–1.855) | 1.454 (1.366–1.838) | 255.4 (205.8–281.6) | 267.9 (211.3–308.0) |
| `fabric status` | 0.101 (0.093–0.117) | 0.097 (0.088–0.110) | 43.5 (41.8–44.9) | 46.4 (45.4–47.3) |

- Every command exited 0 and started as many processes with either build.
- The load was 7.9 to 15.2 during the commands.
- Peak memory rose by about 3 MB in every command but `loom lint-limits`, `version` included.
  In `version`, `--help`, `board list`, `config gate --resolved` and `fabric status` that is past the limit of 5 %.
  In 15 more runs of `version` with both builds and a fresh copy of each, all in turn,
  the medians were 44.7 MB before and 44.9 after, and 45.4 for both copies.
  So the rise is not the cut's.
