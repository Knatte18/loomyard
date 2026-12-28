# Measured: the repeated readings of a gate run's result

```yaml
date: 2026-12-28
commit: 73232202b
by: cuts-gate-reports, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-gate-reports | 73232202b, 96127fc09 | 40,281 → 40,278 | 58,012 → 57,565 | 55,790 → 55,341 | 764.1 → 781.2 | 55.0 → 77.9 | 104,508 → 104,474 | none over the limit | `version` 41.5 → 45.1 MB, not from the cut, see Spread | none | 3.2 to 15.8 | The tests start 447 fewer processes and make 449 fewer git calls. Tests fell by 3, each named below. The other reason: one reading of the text that decides what a landing runs again. |

## Tests that are gone

13 names are gone and 10 are new.

- `TestPackagesFailedOutsideTests` with its four cases.
  `TestFailureReportReadersDifferOverOneReport` replaces it and is, with its nine cases, all that is new.
  It reads one shared report with every reader, `PackagesFailedOutsideTests` among them:
  its first case holds the output line that looks like such a package, `a cut` the line past the cut,
  and `a package that left a process running, twice` a package named more than once.
  The case of a log with no report rests on `TestFailedTests/a log with no report names none`,
  since one parse now serves every reader.
- `TestParsePorcelainZ` with its seven cases tested a parser of git's status output that is gone.
  `TestVerify_Scenario/DirtyPaths names special and renamed paths verbatim` reads such paths from a real repository,
  and the status test of `internal/gitrepo` covers modified, added, untracked and renamed files.
  The status test of `internal/gitrepo` also covers a copied file and a rename git sees in the worktree alone.

## Spread

Gate calls, one on each side, both green:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798464101950763086-3373358 | before | 764.1 | 55.0 | 58,012 | 55,790 | 40,281 |
| 1798464805016896407-3470941 | after | 781.2 | 77.9 | 57,565 | 55,341 | 40,278 |

CPU time rose by 2.2 %, under the limit of 10 %, so neither side was run again.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.030 (0.025–0.054) | 0.024 (0.021–0.054) | 41.5 (38.6–43.2) | 45.1 (43.6–46.7) |
| `--help` | 0.026 (0.021–0.050) | 0.023 (0.020–0.046) | 41.2 (40.2–43.1) | 44.1 (43.1–46.0) |
| `board list` | 0.194 (0.177–0.346) | 0.190 (0.170–0.355) | 47.8 (46.2–50.2) | 51.0 (49.6–53.1) |
| `config gate --resolved` | 0.041 (0.036–0.081) | 0.041 (0.035–0.080) | 43.4 (41.8–45.6) | 46.6 (46.0–49.0) |
| `quarry toc internal/gatecli` | 0.833 (0.743–0.936) | 0.826 (0.747–0.960) | 77.5 (72.7–81.8) | 80.8 (77.3–86.7) |
| `loom peers` | 0.092 (0.084–0.171) | 0.099 (0.083–0.187) | 64.3 (62.0–66.6) | 67.9 (66.0–69.3) |
| `loom lint-limits` | 0.727 (0.652–1.266) | 0.712 (0.679–1.384) | 262.6 (213.8–272.1) | 250.0 (213.6–274.5) |
| `fabric status` | 0.101 (0.085–0.143) | 0.097 (0.088–0.137) | 43.1 (42.2–44.3) | 46.6 (45.9–48.4) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by about 3 MB for every command but `loom lint-limits`, past the limit of 5 % for six of them.
  `version` and `--help` rose with the rest, and they run none of the changed code.
  Outside the sandbox, 11 runs of `version` on each build in turn gave 45,672 KB before and 46,264 KB after, 1.3 % apart,
  and fresh copies of the two files gave 45,436 and 46,044 KB.
  So the rise is taken for a matter of the sandboxed series, not of the cut; its cause was not found.
