# Measured: copies of loading, looking up and moving a config key

```yaml
date: 2026-12-28
commit: 73232202b
by: cuts-config-loading, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-config-loading | 73232202b, a9eda4ff0 | 40,281 → 40,282 | 58,011 → 58,018 | 55,789 → 55,794 | 769.7 → 773.1 | 55.2 → 58.8 | 104,508 → 104,523 | none over the limit | `config gate --resolved` 43.4 → 46.8 MB, not from the cut, see Spread | none | 3.8 to 11 | 1 more test, for the switch between short and whole warnings, which no test of `internal/logger` covered. No other figure moved because of the cut. The other reason: a rule for decoding, setting, looking up or moving a config key now has one place, where twelve loaders had missed the mark for a wrong value. |

## Tests that are gone

None.
The one new name is `TestShortenWarnings_PrintsOneLinePerFaultUntilWholeWarningsReturn` of `internal/logger`.

Assertions on removed code went from three tests that stay:
`TestLayerFile` no longer asserts `LocalKeys` and `LocalDenied`,
`TestModules_SeedOnlyAndHubWideFlags` no longer holds each registry row equal to its spec, since the row is filled from it,
and `TestModules_EveryTemplateKeyClassified` no longer asserts that a module has only one of `LocalKeys` and `LocalDenied`,
since both fields are gone, while it still holds each module's keys to its record.

## Spread

Gate calls:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798464195514071953-3391068 | before | 73232202b | 769.7 | 55.2 | 58,011 | 55,789 | 40,281 | green |
| 1798465513359457433-3663156 | after | 1fa0998bf | 772.8 | 86.8 | not read | not read | 39,077 | red, void |
| 1798465664774798923-3712639 | after | a9eda4ff0 | 773.1 | 58.8 | 58,018 | 55,794 | 40,282 | green |

The void call failed three tests because of the cut, and `a9eda4ff0` mends them:

- `TestRegistration_MatchesDeclarers` of `internal/configreg` read the templates that registry rows no longer name.
  It now reads the specs they name.
- `TestToldGeometryInvariant_AllowlistOnly` of `internal/battenshed` still listed an import the package had lost.
- `TestOverview_RealFilePassesCheck` of `internal/pattern` found `PATTERN-config-layers` 2 bytes over its cap.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.029 (0.022–0.070) | 0.027 (0.021–0.039) | 41.7 (41.0–42.5) | 44.6 (43.8–46.5) |
| `--help` | 0.026 (0.023–0.042) | 0.025 (0.020–0.038) | 40.9 (40.1–41.5) | 43.6 (43.0–44.5) |
| `board list` | 0.206 (0.183–0.282) | 0.194 (0.182–0.291) | 47.7 (46.4–48.4) | 50.7 (49.4–52.0) |
| `config gate --resolved` | 0.043 (0.035–0.059) | 0.039 (0.033–0.054) | 43.4 (42.0–44.1) | 46.8 (45.5–47.9) |
| `quarry toc internal/gatecli` | 0.824 (0.757–0.878) | 0.819 (0.786–0.888) | 78.1 (74.2–84.3) | 81.5 (78.1–86.7) |
| `loom peers` | 0.124 (0.106–0.177) | 0.128 (0.104–0.156) | 71.0 (68.3–72.0) | 72.9 (71.6–74.4) |
| `loom lint-limits` | 0.781 (0.699–1.006) | 0.804 (0.704–1.143) | 253.5 (213.1–286.6) | 269.4 (213.3–293.0) |
| `fabric status` | 0.099 (0.082–0.128) | 0.098 (0.090–0.112) | 43.3 (41.9–44.0) | 46.3 (45.3–47.3) |

- Every command exited 0 and started as many processes with either build.
- The CPU time of `config gate --resolved`, which reads the changed code most, did not rise.
- Peak memory rose by 2 to 3 MB in every command but `loom lint-limits`, `version` included.
  In `version`, `--help`, `board list`, `config gate --resolved` and `fabric status` that is past the limit of 5 %.
  The rise does not come from the cut's code.
  15 more runs of `version` with each build, after the series and in the same kind of sandbox, gave 44.5 MB before and 44.7 MB after,
  and a fresh copy of each binary 44.3 and 44.7 MB.
  The cause is not known; `cuts-launch-wiring` saw the same rise.
- `loom lint-limits` rose by 6 % in the median, but its runs spread over 73 to 80 MB with either build and cover nearly the same range.
