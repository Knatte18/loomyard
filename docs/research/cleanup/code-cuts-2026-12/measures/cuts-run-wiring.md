# Measured: one wiring for the driver of batten and loom, and small copies beside it

```yaml
date: 2026-12-28
commit: 87bbf0bd1
by: cuts-run-wiring, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-run-wiring | 87bbf0bd1, 4f71a90cc | 39,894 → 39,889 | 57,570 → 57,575 | 55,351 → 55,357 | 862.2 → 898.0 | 102.5 → 115.6 | 104,173 → 104,171 | none over the limit | `loom lint-limits` 278.8 → 242.7 MB, chance, and `version` 41.8 → 44.9 MB, cause not known, see Spread | none | 9.3 to 21.3 | 5 fewer tests, all of removed code or covered by another test. The peak memory of `version`, `--help`, `board list`, `config gate --resolved` and `loom lint-limits` passed its limit too, see Spread; no code of the cut is known to cause it. The other reason: both drivers read a pause and name their files through one wiring, so a fix to either reaches both. |

## Tests that are gone

6 names are gone and 1 is new.

- `TestClassifyStatusRead` with its 4 cases tested only the removed `ClassifyStatusRead`.
  The read of a status file already answers a missing directory as a missing file, with no error.
- `TestDriverReportPath` is now `TestDriveReportsFilesOfOneSecondGetNamesOfTheirOwn` in `internal/sheddriver`,
  where the naming of the files moved.
  It holds the timestamp, the four random characters and the different names within one second, as before,
  and the saving of an envelope too.

## What was left out

- Moving `newestAttemptsFor` to `loomengine`: it was already gone.
  Both drivers call `sheddriver.NewestAttempts`.
- The unused field `verifySource.publishCommand`, which the source names beside this cut, was not part of it.

## Spread

Gate calls, one on each side:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798472066489943122-2033286 | before | 87bbf0bd1 | 862.2 | 102.5 | 57,570 | 55,351 | 39,894 | green |
| 1798472560820980908-2168029 | after | 4f71a90cc | 898.0 | 115.6 | 57,575 | 55,357 | 39,889 | green |

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.032 (0.022–0.087) | 0.031 (0.022–0.047) | 41.8 (41.2–43.2) | 44.9 (44.1–46.5) |
| `--help` | 0.027 (0.021–0.055) | 0.027 (0.022–0.043) | 41.2 (40.5–41.9) | 44.1 (43.0–44.8) |
| `board list` | 0.148 (0.119–0.225) | 0.141 (0.119–0.220) | 47.7 (46.4–48.7) | 50.7 (49.9–52.4) |
| `config gate --resolved` | 0.048 (0.039–0.070) | 0.045 (0.039–0.067) | 44.7 (42.9–45.4) | 47.1 (46.5–48.8) |
| `quarry toc internal/gatecli` | 0.872 (0.823–0.976) | 0.886 (0.824–0.967) | 79.2 (77.7–83.0) | 83.1 (79.2–88.1) |
| `loom peers` | 0.951 (0.804–1.285) | 0.886 (0.782–1.308) | 108.5 (107.6–110.7) | 112.0 (110.8–114.3) |
| `loom lint-limits` | 0.902 (0.740–1.358) | 0.868 (0.743–1.310) | 278.8 (213.2–291.5) | 242.7 (212.1–292.2) |
| `fabric status` | 0.095 (0.088–0.127) | 0.099 (0.087–0.124) | 43.9 (42.8–45.1) | 46.9 (44.4–47.8) |

- Every command exited 0 and started as many processes with either build.
- No command was left out: the cut changes the output of none of the eight.
- Peak memory rose by 2 to 4 MB in every command but `loom lint-limits`, also in `version`, which runs none of the cut's code.
  The rise is past the limit of 5 % in `version` (7.4 %), `--help` (7.0 %), `board list` (6.3 %)
  and `config gate --resolved` (5.4 %),
  and below it in `quarry toc` (4.9 %) and `loom peers` (3.2 %); `fabric status` has no memory limit.
  [The cut before this one](cuts-run-verbs-and-rows.md) saw the same rise, which nearly went away with fresh copies of both binaries.
  That check was not repeated here, and the cause is not known.
- The runs of `loom lint-limits` spread over the same 212 to 292 MB with either build, so the lower median is chance.
