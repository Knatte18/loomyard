# Measured: readers of old account and token files

```yaml
date: 2026-12-28
commit: bec6ed766
by: cuts-old-account-records, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-old-account-records | bec6ed766, 61543b7bd | 40,013 → 39,996 | 57,611 → 57,626 | 55,393 → 55,404 | 837.3 → 861.1 | 171.6 → 123.9 | 104,268 → 104,210 | none over the limit | `loom lint-limits` 232.6 → 270.4 MB, not shown to come from the cut, see Spread | none | 6.8 to 33.1 | 17 fewer tests, past the limit; no other figure shows an effect of the cut. The other reason: three finished moves of old files no longer have to be read, kept compiling and tested, and a reading of an account's usage opens one file in place of one more for every hub, which none of the measured commands shows. |

## Tests that are gone

20 names are gone and 3 are new.
The names of `internal/beamcli` stand twice in the after log, since the gate ran that package once more by itself;
each name counted once, nothing else differs.

These tested only removed code, and need no other test:

- `TestClaude_MigratesTheRetiredAccounts` with its five cases: the move of the retired account list into the registry
- `TestClaude_UsageIsMachineWide/ABlockStillAheadInAnyHubsPerHubRecordReadsAsABlock`
  and `TestClaude_UsageIsMachineWide/TheFirstReadTakesTheNewestPerHubReadingOnce`: the usage records per hub
- `TestLocateSessions/a_retired_account_list's_config_directory_is_searched`
  and `TestLocateSessions/a_retired_account_list's_config_directory_under_~/_is_expanded_against_the_home_directory`:
  the search of the retired list's directories
- `TestCredentialDir_LinkedOldPlaceTokens`, `TestCredentialDir_MovesOldPlaceTokens`
  and `TestCredentialDir_UnreadableOldPlace`: the move of the token files.
  `TestCacheDirRedirection_HonoursOverride` checks the path of the credential directory.

These have a successor:

- The three cases of `TestLoadConfig` named `the_retired_keys_read_as_absent_with_a_warning` asserted the warning,
  which is gone, and that the file loads.
  `TestLoadConfig/a_machine_file_holding_the_retired_keys_loads_as_if_it_did_not` holds the second.
- It also covers `TestPrepare_ExportsTheResolvedAccount/TheRetiredAccountKeysBesideTheRegistryLeaveTheRegistry`
  and `TestPrepare_ExportsTheResolvedAccount/TheRetiredAccountKeysReadAsAbsentSoNoAccountIsRegisteredAndTheLaunchIsRefused`:
  with the keys absent from the loaded config, a launch cannot see them.
- `TestClaude_AccountOverview/EachRegisteredAccountShowsItsWindowsAndAWarningNamesARetiredKey`
  is now `TestClaude_AccountOverview/EachRegisteredAccountShowsItsWindows`, without the warning.
- `TestLocateSessions/a_kept_run_directory's_recorded_config_directory_is_searched_when_the_machine_file_holds_no_retired_keys`
  is now `TestLocateSessions/a_kept_run_directory's_recorded_config_directory_is_searched`.

## Spread

Gate calls, one on each side:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798471240731974161-1788870 | before | bec6ed766 | 837.3 | 171.6 | 57,611 | 55,393 | 40,013 | green |
| 1798471736544287182-1936893 | after | 61543b7bd | 861.1 | 123.9 | 57,626 | 55,404 | 39,996 | green |

Gate CPU rose by 2.8 %, under the limit of 10 %, so neither side was repeated.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.031 (0.026–0.060) | 0.030 (0.026–0.049) | 41.7 (41.2–42.8) | 44.6 (43.7–45.9) |
| `--help` | 0.028 (0.024–0.061) | 0.028 (0.023–0.040) | 41.4 (40.0–42.6) | 43.8 (42.6–44.4) |
| `board list` | 0.154 (0.119–0.245) | 0.151 (0.129–0.250) | 47.3 (46.3–50.3) | 50.2 (49.5–51.4) |
| `config gate --resolved` | 0.050 (0.039–0.061) | 0.049 (0.041–0.061) | 44.0 (42.8–45.3) | 46.7 (45.9–47.6) |
| `quarry toc internal/gatecli` | 0.919 (0.900–0.945) | 0.884 (0.855–0.945) | 78.8 (75.2–82.3) | 83.3 (79.7–85.9) |
| `loom peers` | 1.009 (0.893–1.352) | 0.953 (0.874–1.359) | 108.2 (106.8–111.1) | 111.3 (110.1–114.9) |
| `loom lint-limits` | 1.087 (0.893–1.557) | 1.100 (0.948–1.575) | 232.6 (212.3–316.6) | 270.4 (213.1–318.4) |
| `fabric status` | 0.105 (0.093–0.143) | 0.103 (0.083–0.136) | 43.3 (42.3–45.0) | 45.8 (45.3–47.0) |

- Every command exited 0 and started as many processes with either build.
- The load was 9.3 to 20.5 during the commands.
- Peak memory rose by 2 to 5 MB in every command but `loom lint-limits`, `version` included.
  In `version`, `--help`, `board list`, `config gate --resolved` and `quarry toc` that is past the limit of 5 %.
  `cuts-old-config-rewrites`, `cuts-config-loading` and `cuts-launch-wiring` saw a like rise.
  `cuts-config-loading` found it gone when it ran `version` 15 more times with each build.
  That check was not repeated here, and the cause is not known.
- `loom lint-limits` rose by 16 % in the median, but its runs spread over 104 to 105 MB with either build
  and cover the same range.
