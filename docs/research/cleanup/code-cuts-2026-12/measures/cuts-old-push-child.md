# Measured: the detached push child nothing starts

```yaml
date: 2026-12-28
commit: b7929e6db
by: cuts-old-push-child, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-old-push-child | b7929e6db, d1a61bc4c | 40,427 → 40,396 | 56,089 → 56,047 | 53,871 → 53,832 | 778.2 → 778.1 | 56.2 → 84.6 | 103,969 → 103,924 | none over the limit | `version` 41.5 → 45.0 MB, not an effect of the cut, see Spread | none | 3.8 to 5.9 | 31 fewer tests, all of removed code. The other reason: a pair is pushed by one function where two stood, and the test hubs now push the way production does. |

## Tests that are gone

31 names are gone and none is new.

They tested only removed code:

- `TestTeardownLockRules` with its cases `AWorktreeGone`, `CoveredChild`, `EveryWorktreeThere`, `LockComesBeforeThePaths`,
  `LockHeldByARemoval`, `LockNotYetTried`, `LockWon`, `ParentLockedChildIgnoresThePause`, `PathsNotYetRead`
  and `PauseComesBeforeTheLock`: the rule for when the old child gave up is gone.
- `TestSync_DeferrableExitsUnderACoveringPause` with its cases `DeferrableCoveredSucceedsUntouched`
  and `DeferrableUncoveredReachesTheBoard`: the hidden `--deferrable` flag is gone.
- `TestNetwork/a_Defer_gate_covered_by_a_hub_entry_calls_the_deferral_once_and_never_sleeps`,
  `TestNetwork/a_Defer_gate_whose_deferral_returns_waits_until_the_entry_is_lifted`,
  `TestNetwork/a_Defer_gate_with_no_deferral_stored_waits_until_the_entry_is_lifted`
  and `TestNetwork/a_Defer_gate_with_nothing_covering_calls_no_deferral_and_marks_its_operation`:
  the gate no longer defers.
- `TestRootWiring/root_hook_reads_the_pause_slug` with its cases `DeclaredButUnset`, `NotDeclared`, `SetToEmpty` and `SetToSlug`,
  and `TestRootWiring/root_hook_reads_the_detached_child` cases `DeferrableSet`, `ParentLockedBesidePauseSlug`
  and `PauseSlugSet`: the flags are gone.
- `TestInstallNetworkGate_TellsThePairsSlugAndInstallsNothingOutsideAHub` cases `DeferrableUnderHubEntry` and `TellsItsSlug`:
  no process defers, and none is told its slug.
- `TestSandboxedRoleGuard/a_push's_path_flags_pass_only_for_the_role's_own_pair_or_a_pair_under_its_own_sandbox_root`:
  the path flags are gone.

Another test covers them:

- `TestCommand_PushAndSyncFlow/BypassPushAdvancesBothUpstreamsAndPointsTheTraceSinkAtItsHub`:
  the bypass is gone, and the push steps of the same test hold that `lym fabric push` advances both sides.
- `TestSync_DeferrableExitsUnderACoveringPause/PlainCoveredWaitsThenReachesTheBoard`:
  the waiting cases of `TestNetwork` hold that a covered call waits and then goes ahead.

## Spread

Gate calls:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798441366369058948-1467277 | before | 778.2 | 56.2 | 56,089 | 53,871 | 40,427 |
| 1798441865376733723-1524645 | after | 778.1 | 84.6 | 56,047 | 53,832 | 40,396 |

- `internal/fabriccli` starts 43 fewer processes, most of the fall.
- `internal/hubforge` and `internal/hubgeom`, which make many pairs, start as many as before.
- `internal/landingshed` rose from 954 to 962, one git call for each of its eight pairs:
  the push of a pair lists the commits its parent has not pushed twice, where the old push listed them once,
  and the parent of those pairs had an unpushed commit.
  The test now pushes that commit first, so the list is empty and starts no process.
  That edit came after the measured runs, so the table and the gate calls above still hold the rise.
  The tier1 run of 2026-12-28 08:18:38, made with the edit in place,
  counts 952 processes and 952 git calls for the package, against 954 before the cut.
  That run is call `1798442315367699631-1579163`, made under another gate key than the two in the table.
- `internal/loomcli` rose from 5,225 to 5,236, within the 5,201 to 5,234 of its latest landings but for two processes.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.030 (0.027–0.046) | 0.028 (0.024–0.038) | 41.5 (40.3–43.0) | 45.0 (44.2–45.6) |
| `--help` | 0.027 (0.025–0.033) | 0.027 (0.022–0.033) | 40.9 (40.2–42.9) | 43.7 (43.1–45.7) |
| `board list` | 0.48 (0.45–0.54) | 0.47 (0.43–0.51) | 48.2 (47.3–50.5) | 51.3 (50.2–52.3) |
| `config gate --resolved` | 0.044 (0.038–0.064) | 0.039 (0.035–0.049) | 43.1 (42.7–44.4) | 46.2 (45.5–47.2) |
| `quarry toc internal/gatecli` | 0.78 (0.75–0.90) | 0.78 (0.74–0.90) | 77.5 (72.1–81.5) | 81.1 (76.4–84.1) |
| `loom peers` | 0.44 (0.42–0.49) | 0.45 (0.42–0.52) | 100.4 (99.7–101.8) | 104.2 (103.0–105.7) |
| `loom lint-limits` | 0.85 (0.80–0.99) | 0.84 (0.78–1.00) | 252.9 (212.5–294.8) | 258.6 (211.4–316.8) |
| `fabric status` | 0.46 (0.37–0.54) | 0.46 (0.37–0.55) | 177.6 (140.9–178.6) | 180.6 (144.0–181.9) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by about 3 MB in every command, past the limit of 5 % in the four smallest.
  The cut is not the likely cause: nine runs of `version` with each build outside the script's sandbox
  peaked at a median of 45,440 KB before and 45,556 KB after,
  and fresh copies of the two builds at 45,500 and 45,744 KB.
  How the system had cached the two files is the likely cause, not proven.
