# Measured: the copies of "does it run" and "is it locked"

```yaml
date: 2026-12-28
commit: 8645634b0
by: cuts-process-and-locks, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-process-and-locks | 8645634b0, 94ae51339 | 40,449 → 40,440 | 56,966 → 56,965 | 54,753 → 54,750 | 789.8 → 805.7 | 55.6 → 73.2 | 104,110 → 104,098 | none over the limit; `version` 0.030 → 0.027 s | `version` 41.8 → 45.1 MB, over the limit but not from the cut, see "Spread" | none | 1.8 to 3.3 | Tests fell by 9, each named below. No other figure shows an effect. The reason is one answer to each question: the copies disagree on a reused process id and on one that has exited. |

Of the copies the studies list for replacement, one was left.
`loomcli/entryobservation.go` answers a missing lock directory with "nothing observed", not with "not held".
`loomPreStepUnmarked` in `loomcli/arm.go` and `battenPreStepUnmarked` in `battencli/arm.go`,
which the studies do not list, keep a probe of their own that creates the lock's directory first.

## Tests that are gone

13 names are gone and 4 are new.

- `TestCheckAlive` with its four cases tested a function that is gone.
  `TestIsRunning` in `internal/proc` now asks the shared predicate the same four questions,
  and adds a process that exited unreaped.
  `TestIsRunning` stands in `proc_linux_test.go` and so runs on Linux only,
  while three of the four removed cases ran on every platform.
- `TestJoinable/StartReadingUnavailable` gave a live runner with a recorded start whose current start could not be read,
  through an injected function that is gone.
  No test makes a start unreadable now.
  The new `NoRecordedStart` covers another case, a record with no start.
- `TestJoinable/WindowsPidWithTheRecordedCreationTime`, `WindowsPidWithAnotherCreationTime`
  and `WindowsCreationTimeUnreadable` ran the Windows branch of `gatecli`'s own reading on Linux, through injected functions.
  That reading is gone.
  `TestCreationTime` covers the creation time, but no test on Linux reaches the shared reading's fallback to it.
- `TestStartCapture/ProbeLock reads a missing directory as free and creates nothing` tested a function that is gone.
  `TestTryAcquireWriteLock` makes the same check of `lock.Held`.
- Three cases of `TestDownCmd_WaitsForTheWatchdogOnlyWhenItEndedTheServer` are renamed,
  since every case now uses a real lock:

| Gone | New |
|---|---|
| `ended the server, lock held twice then free` | `ended the server, lock held then released` |
| `ended the server, real probe over a free lock` | `ended the server, lock free` |
| `ended the server, real probe with no scratch directory` | `ended the server, no scratch directory` |

## Spread

- **Gate before:** call `1798442647496510895-1624844`.
- **Gate after:** call `1798443281469358118-1697665`.
  It ran `internal/loomcli` once more alone, since that package had passed its cost baseline.
  The names of that second run are left out of the comparison.
- **Void:** calls `1798443049317806792-1672352` on `451fe547c` and `1798443161544359703-1686409` on `816463581`.
  Tests in `internal/loomcli` failed in both.
  One made the probe of a lock fail through a missing directory, which now reads as free;
  the other relied on the probe to create a directory.
  Only the tests changed after them.
- **Commands:** 15 rounds of both builds in turn, and one traced run of each.
  Every exit code was 0.
  Each cell is the median, with the lowest and highest in parentheses.

| Command | CPU s before | CPU s after | Peak MB before | Peak MB after |
|---|---|---|---|---|
| `version` | 0.030 (0.026–0.039) | 0.027 (0.024–0.032) | 41.8 (40.2–42.8) | 45.1 (44.1–45.7) |
| `--help` | 0.027 (0.024–0.032) | 0.026 (0.022–0.037) | 40.9 (39.9–42.0) | 43.9 (43.2–44.5) |
| `board list` | 0.444 (0.388–0.523) | 0.436 (0.397–0.480) | 48.2 (46.6–49.2) | 51.1 (50.4–52.4) |
| `config gate --resolved` | 0.045 (0.039–0.052) | 0.041 (0.038–0.052) | 43.4 (42.0–44.3) | 46.3 (45.6–47.5) |
| `quarry toc internal/gatecli` | 0.798 (0.759–0.935) | 0.793 (0.755–0.921) | 77.3 (71.7–80.9) | 81.1 (76.1–85.4) |
| `loom peers` | 0.364 (0.344–0.455) | 0.368 (0.347–0.436) | 98.1 (95.7–100.3) | 100.3 (99.0–103.6) |
| `loom lint-limits` | 1.132 (0.997–1.206) | 1.087 (1.043–1.187) | 245.7 (212.3–309.8) | 251.8 (208.4–313.4) |
| `fabric status` | 0.468 (0.435–0.534) | 0.465 (0.431–0.556) | 177.6 (177.1–179.2) | 180.7 (145.2–181.9) |

Peak memory rose by 6 to 8 % for the four smallest commands, over the limit of 5 %.
The rise is about 3 MB whatever the command does, so `version` was run again a few minutes later, outside the sandbox:
15 rounds in turn of both files and of a fresh copy of each.

| File | Peak MB of `version` |
|---|---|
| before | 44.4 (43.8–45.1) |
| before, copied | 44.6 (43.8–45.2) |
| after | 44.8 (44.4–45.7) |
| after, copied | 44.8 (43.6–46.2) |

The difference was gone, and the unchanged before file had itself risen from 41.8 to 44.4 MB.
So the figure follows something outside the build, most likely how the system holds the file in memory;
that cause was not tested.
