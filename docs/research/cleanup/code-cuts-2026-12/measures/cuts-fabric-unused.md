# Measured: hooks nothing sets, an unseen git hook and unused reads

```yaml
date: 2026-12-28
commit: 66260afa3
by: cuts-fabric-unused, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-fabric-unused | 66260afa3, 4a0221973 | 40,408 → 40,396 | 56,888 → 56,857 | 54,673 → 54,640 | 780.8 → 785.9 | 60.7 → 110.3 | 104,088 → 104,047 | none over the limit | `version` 41.6 → 45.3 MB, not an effect of the cut, see Spread | none | 1.9 to 8.9 | 12 fewer tests, all of removed code. The other reason: a slug's archive tags are listed by one function where two stood, the push lock has one holder record where it had two, and the engine has no branches left that only a deleted test took. |

## Tests that are gone

13 names are gone and one is new.

One is renamed:

- `TestAdd_WiresAPairAndRollsBackAFailedOne/WiresThePairAndInstallsLymsHook` is now `/WiresThePair`:
  lym installs no hook, and the rest of the case stands.

They tested only removed code:

- `TestAddRollback/AtTheHook`: adding a pair has no step that installs a hook, so none can fail there.
- `TestWaitOnPushLockAgain` with its cases `FreeStops`, `HeldAtTheBoundStops`, `HeldUnderTheBoundWaits`
  and `HeldWithNoBoundStops`: nothing set a bound, so the wait and its rule are gone.
- `TestBuilder`: the builder of made-up snapshots is gone.

Another test covers them:

- `TestDescribePushLockHolder` with its cases `DeadHolder`, `EmptyObject` and `LiveHolder`:
  the wording is gone, and `internal/lock/lock_test.go` holds what the lock's own holder note says.
- `TestRecordsReadRules/TagsOrderByTimeThenNameWithOriginMarks`:
  the case `WithRemote` in `internal/fabricengine/broadflows_test.go` lists a slug's tags over real repositories,
  with a set-aside tag, a tag only origin holds and an archive tag both sides hold, ordered by date and then by name.

## Spread

Gate calls:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798443619496210612-1737608 | before | 780.8 | 60.7 | 56,888 | 54,673 | 40,408 |
| 1798444735962001446-1873950 | after | 785.9 | 110.3 | 56,857 | 54,640 | 40,396 |

- Call 1798444611594068114-1848361 ran on `7dc86f14a` and is no figure:
  one test failed on the farm, so the tests that need this machine did not run.
  Listing a slug's tags opened the repository twice, and a config that broke in between gave another error.
  `4a0221973` opens it once, and the test passes unchanged.
- `internal/loomcli` starts 18 fewer processes, `internal/fabricengine` 11 fewer and `internal/ideengine` 6 fewer;
  four other packages differ by 2.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.027 (0.023–0.047) | 0.027 (0.021–0.036) | 41.6 (39.4–42.4) | 45.3 (44.4–46.3) |
| `--help` | 0.025 (0.021–0.038) | 0.025 (0.022–0.035) | 41.1 (39.3–42.0) | 43.9 (42.7–44.3) |
| `board list` | 0.39 (0.37–0.47) | 0.38 (0.36–0.45) | 47.8 (46.8–48.4) | 51.3 (50.8–52.7) |
| `config gate --resolved` | 0.040 (0.035–0.052) | 0.040 (0.033–0.057) | 43.5 (42.6–44.8) | 46.6 (46.0–47.9) |
| `quarry toc internal/gatecli` | 0.83 (0.76–0.86) | 0.81 (0.76–0.88) | 79.5 (72.9–84.6) | 80.9 (77.0–84.9) |
| `loom peers` | 0.16 (0.15–0.21) | 0.16 (0.15–0.22) | 74.7 (73.8–76.1) | 78.3 (77.3–80.7) |
| `loom lint-limits` | 0.76 (0.71–0.93) | 0.77 (0.72–0.85) | 241.9 (207.0–292.5) | 250.0 (210.4–296.6) |
| `fabric status` | 0.46 (0.39–0.53) | 0.46 (0.37–0.51) | 177.6 (141.3–178.3) | 180.8 (144.6–182.0) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by 1 to 8 MB in every command, past the limit of 5 % in four of the five smallest.
  The cut does not cause it: the state of the file on disk does.
  A copy of the after build, the same byte for byte, peaked at a median of 46,072 KB in 15 runs of `version`,
  where the file it was copied from peaked at 57,696 KB in the same minute.
  A copy of the before build peaked at 45,568 KB, so the two builds differ by 1 %.
- The binary is 41 KB smaller, below the limit.
