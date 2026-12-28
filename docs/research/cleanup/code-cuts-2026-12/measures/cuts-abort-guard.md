# Measured: the abort check written in every command

```yaml
date: 2026-12-27
commit: 457db6b53
by: cuts-abort-guard, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-abort-guard | a6c97f889, 767d23549 | 40,416 → 40,416 | 54,704 → 54,714 | 52,499 → 52,511 | 758.5 → 776.3 | 58.1 → 58.1 | 103,617 → 103,593 | none over the limit | `config gate --resolved` 44.0 → 47.5 MB, not measured again, see Spread | none | 11.3 to 40.3 | Peak memory passed its limit on `version`, `--help`, `board list` and `config gate --resolved`; a second series did not show the rise again on the first two, and the other two were not measured again. The reason is one rule in one place: 209 copies of the abort check are now one, so a new command cannot forget it and act after a refusal. |

## Tests that are gone

- `TestWrap_ShortCircuitsAfterAbort` with its cases `WrapRun` and `WrapRunCtx`:
  it tested the check inside the two wrappers, which is gone.
  `TestExecute_AbortedPreRunSkipsEveryRunEButAGroups` covers the rule for every command, in its cases `Leaf` and `Group`.

The list of names after the cut holds the seven names of `TestActionFlow_OverOneHub` twice.
The gate ran the package `internal/actioncli` once more alone, since its cost was past the baseline and the cut touches it.

## Spread

Gate calls:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798410172553466178-1472643 | before | 758.5 | 58.1 | 54,704 | 52,499 | 40,416 |
| 1798410408421252992-1598771 | after, void | 766.2 | 75.8 | 54,712 | 52,508 | 40,395 |
| 1798410527591871041-1637294 | after | 776.3 | 58.1 | 54,714 | 52,511 | 40,416 |

The void run failed one test, `TestALeftProcessFailsThePackage` in `lymnet/testkit/testmain`, which the cut does not touch:
the test's check read an empty command line for the process left running, where it wants `sleep 60`.
After the failure the 30 tests the farm lacks a program for did not run on this machine either.
The same commit passed in the next run.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.039 (0.029–0.064) | 0.037 (0.027–0.055) | 42.0 (40.1–43.6) | 45.3 (44.0–47.1) |
| `--help` | 0.036 (0.025–0.060) | 0.036 (0.028–0.056) | 41.6 (39.6–43.1) | 43.8 (42.6–46.1) |
| `board list` | 2.85 (2.30–3.73) | 3.15 (2.16–3.92) | 53.3 (50.3–55.6) | 56.4 (53.5–57.8) |
| `config gate --resolved` | 0.071 (0.043–0.085) | 0.068 (0.044–0.080) | 44.0 (42.6–47.0) | 47.5 (46.4–51.2) |
| `quarry toc internal/gatecli` | 0.92 (0.87–0.99) | 0.93 (0.85–1.00) | 80.7 (76.8–84.9) | 84.4 (82.0–90.0) |
| `loom peers` | 0.40 (0.25–0.49) | 0.37 (0.25–0.47) | 77.5 (76.0–79.7) | 80.6 (78.3–82.1) |
| `loom lint-limits` | 1.01 (0.66–1.30) | 0.88 (0.77–1.24) | 225.9 (209.6–233.5) | 234.1 (219.4–239.2) |
| `fabric status` | 0.59 (0.48–0.83) | 0.60 (0.46–0.96) | 141.8 (140.6–177.9) | 179.7 (143.8–182.6) |

Peak memory rose by 2 to 4 MB on most commands, `version` among them, which is over the limit of 5 % for the first four in the table.
A second series of 15 runs a few minutes later, over the same two files and a fresh copy of each, did not show it again:

| Command | Before | After | Copy of before | Copy of after |
|---|---|---|---|---|
| `version` | 45.4 MB | 45.8 MB | 45.7 MB | 45.4 MB |
| `--help` | 44.7 MB | 44.4 MB | 44.0 MB | 45.0 MB |

So on these two commands the rise comes from something other than the code.
The likely cause, not proven, is how the system held each file in its cache.
The rise on `board list` and `config gate --resolved` is of the same size, but was not measured again, so its cause is open.
