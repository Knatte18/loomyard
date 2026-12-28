# Measured: the rules both engines held a copy of

```yaml
date: 2026-12-28
commit: 5b38d9b8e
by: cuts-engine-shared-rules, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-engine-shared-rules | 5b38d9b8e, 2d977b9ff | 40,467 → 40,456 | 56,065 → 56,068 | 53,854 → 53,861 | 786.8 → 803.0 | 68.3 → 78.7 | 103,965 → 103,983 | none over the limit | `config gate --resolved` 42.9 → 45.7 MB, not from the cut, see Spread | none | 1.8 to 2.0 | 11 fewer tests, since one test of the slice rule replaces two. No other figure moved because of the cut. The other reason: each rule now stands in one place, where the two engines, the readers of the run directories and the hook verbs each held a copy. |

## Tests that are gone

11 names are gone and none is new.
All belong to `TestSliceReason`, which stood once in each engine and now stands once, in `internal/shuttleengine/batchingnudge`.

- `TestSliceReason` and its cases `EarlierReadOfUnknownTime`, `FileChangedSince`, `FileModifiedAsItWasRead`, `ShortFile`,
  `UnchangedFileReadBefore`, `UnreadFileAtExactlyTheSliceLines`, `UnreadableFile` and `UnstattedLongFile`:
  each name stood twice and stands once now, over the one rule both engines call.
- `TestSliceReason/UnrecordedRead`: only Codex had it.
  The rule no longer takes that fact, and the case
  `LineRangeReadWithoutItsItemAtTheBoundIsSilent` of Codex's batching nudge test covers it.
- `TestSliceReason/UnresolvedPath`: only Codex had it.
  The rule no longer takes that fact either.
  Codex's `sliceBreach` answers such a read as no breach before it asks the rule, and the case
  `LineRangeReadOfAPathThatDoesNotResolveIsSilent` of Codex's batching nudge test covers it.

## Spread

Gate calls:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798440324862876060-1307650 | before | 5b38d9b8e | 786.8 | 68.3 | 56,065 | 53,854 | 40,467 | green |
| 1798441509187564862-1484379 | after | 2d977b9ff | 803.0 | 78.7 | 56,068 | 53,861 | 40,456 | green |

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.030 (0.025–0.049) | 0.026 (0.020–0.032) | 41.3 (40.1–42.4) | 43.9 (42.6–45.2) |
| `--help` | 0.029 (0.024–0.039) | 0.024 (0.022–0.033) | 40.5 (39.4–41.7) | 42.9 (41.6–44.4) |
| `board list` | 0.467 (0.434–0.522) | 0.465 (0.419–0.497) | 47.8 (46.4–48.5) | 50.5 (49.9–51.6) |
| `config gate --resolved` | 0.041 (0.038–0.055) | 0.039 (0.034–0.049) | 42.9 (42.4–43.9) | 45.7 (44.9–46.4) |
| `quarry toc internal/gatecli` | 0.774 (0.743–0.910) | 0.763 (0.732–0.841) | 77.5 (71.8–82.6) | 79.5 (75.9–84.6) |
| `loom peers` | 0.512 (0.485–0.542) | 0.504 (0.490–0.583) | 103.7 (101.7–104.6) | 106.3 (104.9–107.5) |
| `loom lint-limits` | 0.972 (0.919–1.160) | 0.957 (0.894–1.083) | 252.9 (207.2–300.9) | 251.1 (210.8–293.4) |
| `fabric status` | 0.455 (0.371–0.491) | 0.454 (0.433–0.486) | 177.4 (141.1–178.1) | 179.9 (179.1–181.0) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by 2 to 3 MB in every command but `loom lint-limits`, `version` included.
  In four of them, `version`, `--help`, `board list` and `config gate --resolved`, that is past the limit of 5 %.
  The rise does not come from the cut's code.
  15 more runs of `version` with each build, outside the measuring sandbox, gave 44.4 → 43.8 MB,
  and with a fresh copy of each binary 44.4 → 44.0 MB.
  The cause is not known; the cut `cuts-one-send-path` saw the same rise.
