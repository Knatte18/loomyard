# Measured: small second copies in the dobby and the orch

```yaml
date: 2026-12-28
commit: 67562bf30
by: cuts-dobby-orch, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-dobby-orch | 67562bf30, 7559eef55 | 39,824 → 39,818 | 57,560 → 57,565 | 55,337 → 55,344 | 786.5 → 777.5 | 57.6 → 74.4 | 104,155 → 104,151 | none over the limit | `board list` 46.4 → 50.1 MB, not from the cut, see Spread | none | 6.8 to 7.9 | 6 fewer tests, all of removed code. No other figure passed its limit because of the cut. The other reason: the schedule of a daily job, the cache of a polled state file, the writing of a forward file and the sizing of a markdown quote each stand in one place, and a reset that could not happen is gone. |

The after side ran on `7559eef55`.
The later commits `255e9633d`, `758966253` and `29d483f46` change no behaviour:
they move the type `Deps` of `internal/dobbyengine` to a file of its own,
lower one entry of the file length guard,
and reword comments there and in `internal/forwardfile` and `internal/markdownquote`.

## Tests that are gone

6 names are gone and none is new.

They tested only removed code:

- `TestWatcher_PhaseForDifferentStrandIsReset` with its 4 cases:
  they wrote a phase of another strand into the state by hand, and no code writes such a state.
- `TestPrimePaths_JoinsPrimeRoot`: it read `Paths.PrimeRoot`, which nothing else read.

## Spread

Gate calls, one on each side:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798477326649102089-3564876 | before | 67562bf30 | 786.5 | 57.6 | 57,560 | 55,337 | 39,824 | green |
| 1798477904345923445-3750830 | after | 7559eef55 | 777.5 | 74.4 | 57,565 | 55,344 | 39,818 | green |

The after call ran `internal/beamcli` once more, alone, so its log names the tests of that package twice.
The names above come from the lists with each name taken once.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.028 (0.022–0.043) | 0.026 (0.021–0.031) | 42.0 (39.8–43.6) | 45.0 (43.9–45.6) |
| `--help` | 0.027 (0.021–0.034) | 0.024 (0.020–0.027) | 41.5 (40.8–42.3) | 44.1 (43.3–45.2) |
| `board list` | 0.097 (0.085–0.107) | 0.100 (0.083–0.113) | 46.4 (44.8–48.6) | 50.1 (49.1–51.2) |
| `config gate --resolved` | 0.041 (0.034–0.048) | 0.040 (0.034–0.054) | 44.1 (43.1–44.8) | 47.1 (45.7–47.6) |
| `quarry toc internal/gatecli` | 0.847 (0.752–1.014) | 0.823 (0.753–0.912) | 76.4 (73.9–80.8) | 81.5 (76.6–85.1) |
| `loom peers` | 0.444 (0.428–0.513) | 0.441 (0.423–0.503) | 104.6 (103.2–106.8) | 107.8 (106.9–109.1) |
| `loom lint-limits` | 0.951 (0.868–1.061) | 0.956 (0.897–1.021) | 251.7 (207.0–287.5) | 266.4 (238.3–296.2) |
| `fabric status` | 0.095 (0.088–0.107) | 0.096 (0.085–0.105) | 43.9 (42.4–44.8) | 46.5 (45.6–47.4) |

- Every command exited 0 and started as many processes with either build.
- No command was left out: the cut changes none of the eight.
- Peak memory rose in every command, `version` included, and past the limit of 5 % in all but `loom peers`.
  The rise does not come from the cut's code.
  Nine more rounds with a fresh copy of each binary gave `version` 45.7 MB before and 45.3 MB after,
  `config gate --resolved` 48.2 and 48.6 MB, and `loom peers` 108.4 MB on both sides.
  The cause is not known; earlier cuts saw the same rise.
