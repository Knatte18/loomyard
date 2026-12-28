# Measured: the second copy of mail that leaves the hub

```yaml
date: 2026-12-28
commit: f320469c3
by: cuts-mail-and-slack, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-mail-and-slack | f320469c3, f540ee8bb | 40,258 → 40,258 | 57,947 → 57,938 | 55,733 → 55,726 | 844.8 → 781.9 | 70.9 → 71.8 | 104,392 → 104,382 | none over the limit | none over the limit | none | 7.2 to 17.5 | No figure passed its limit, as expected. The other reason: mail to another hub and mail to another machine are kept by one copy of the code until they arrive, where a fix missed in one of two copies loses mail. |

The after gate run and the after build were made at `fe7becc1a`, which adds only reports under `docs/research` to `f540ee8bb`.

## Tests that are gone

One name is gone and one is new, and they are the same test:

- `TestJournal_Fold/a_machine-outbound_line_folds_into_its_own_map_…` is now `…_folds_into_the_outbound_map_…`,
  since both kinds of mail stand in one map.
  It also checks that the entry names no receiving hub.

## Spread

Gate calls, one on each side:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798458098583670401-1923493 | before | f320469c3 | 844.8 | 70.9 | 57,947 | 55,733 | 40,258 | green |
| 1798458482923192154-2082014 | after | fe7becc1a | 781.9 | 71.8 | 57,938 | 55,726 | 40,258 | green |

Gate CPU fell by 7.4 %, under the limit of 10 %, so neither side was run again.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.029 (0.024–0.036) | 0.027 (0.021–0.039) | 44.8 (43.9–46.5) | 44.3 (43.4–45.7) |
| `--help` | 0.029 (0.021–0.041) | 0.027 (0.023–0.040) | 44.1 (43.1–45.4) | 43.9 (42.7–45.0) |
| `board list` | 0.247 (0.218–0.283) | 0.241 (0.212–0.329) | 50.8 (49.9–51.4) | 50.7 (49.7–51.7) |
| `config gate --resolved` | 0.041 (0.035–0.070) | 0.041 (0.036–0.049) | 46.5 (45.7–47.7) | 46.4 (45.8–47.3) |
| `quarry toc internal/gatecli` | 0.845 (0.791–0.903) | 0.843 (0.774–0.942) | 81.2 (79.6–86.1) | 81.4 (78.0–86.5) |
| `loom peers` | 0.639 (0.575–1.117) | 0.622 (0.567–0.962) | 105.8 (104.0–108.9) | 105.3 (103.5–107.5) |
| `loom lint-limits` | 0.931 (0.851–1.301) | 1.045 (0.856–1.300) | 292.3 (211.4–311.7) | 284.5 (213.8–320.8) |
| `fabric status` | 0.097 (0.087–0.119) | 0.095 (0.081–0.116) | 46.5 (45.8–47.2) | 46.3 (45.5–47.0) |

Every command exited 0 and started as many processes with either build.
