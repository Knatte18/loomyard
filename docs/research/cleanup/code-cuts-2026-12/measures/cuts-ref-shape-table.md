# Measured: the table that sorts plan references, and the log lines on bound handles

```yaml
date: 2026-12-28
commit: ff94d1687
by: cuts-ref-shape-table, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-ref-shape-table | ff94d1687, 7ea3d7caa | 40,233 → 40,226 | 56,277 → 56,286 | 54,064 → 54,072 | 765.0 → 774.2 | 57.8 → 90.8 | 103,955 → 103,935 | none over the limit | `board list` 47.3 → 51.2 MB, not held to come from the cut, see Spread | none | 5.1 to 8.8 | 7 fewer tests, each named below. The other reason: the features are gone, and nobody has to keep them working: a policy table with 18 entries that said no more than "is a path" or "is a glyph", and a log line no program read. |

## Tests that are gone

7 names are gone and none is new.
All tested only the removed table:

- `TestRefKindEnumMatchesAllRefKinds` held the table's list of kinds equal to the kinds the classifier declares.
- `TestRefGateConstantsMatchLedger` held the gate names equal to the table's keys.
- `TestLedgerCompleteness` held every gate's policy complete.
- `TestLookupFailsClosedOnUndeclaredKind`, with its three cases, tested the table's lookup:
  - `TestLookupFailsClosedOnUndeclaredKind/PanicsOnMissingKindInPolicy`
  - `TestLookupFailsClosedOnUndeclaredKind/PanicsOnGateAbsentFromLedger`
  - `TestLookupFailsClosedOnUndeclaredKind/HappyPathReturnsClassifiedKindAndDeclaredDisposition`

## The gates answer as before

Commit c674439fe holds both the table and the plain tests that replace it.
Its test `TestPlainKindTestsAnswerAsTheLedger` asks both about a path, a symbol, a glyph and a handle, for each of the 18 gates.
It passed, and went with the table in the next commit.

| Plain test | Gates |
|---|---|
| is a path | directory-target, normalize-path, canonicalize-path, prosa-path-only, untyped-file-rename-pair, disk-checked-target |
| is a symbol | bare-symbol-target |
| is a glyph | glyph-malformed, file-rename-pair, rename-from, resign-target, edit-test-file, unparsed-glyph |
| is a handle | handle-malformed, handle-claims, referenced-handles, rename-to |
| is a glyph or a handle | redundant-target |

## Spread

Gate calls, one on each side, both green:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798450817017499203-2966574 | before | 765.0 | 57.8 | 56,277 | 54,064 | 40,233 |
| 1798451143077099979-3030232 | after | 774.2 | 90.8 | 56,286 | 54,072 | 40,226 |

CPU time differs by 1.2 %, so neither side was run again.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.029 (0.026–0.068) | 0.028 (0.022–0.042) | 41.7 (40.9–42.4) | 44.8 (43.5–46.2) |
| `--help` | 0.026 (0.022–0.043) | 0.025 (0.021–0.037) | 40.8 (39.7–41.7) | 43.2 (41.5–43.9) |
| `board list` | 0.338 (0.308–0.478) | 0.344 (0.308–0.566) | 47.3 (46.4–49.5) | 51.2 (50.3–52.1) |
| `config gate --resolved` | 0.044 (0.035–0.064) | 0.041 (0.031–0.062) | 43.0 (42.0–44.0) | 46.5 (45.6–47.5) |
| `quarry toc internal/gatecli` | 0.846 (0.737–0.948) | 0.819 (0.747–0.912) | 78.6 (75.9–84.2) | 83.3 (78.7–86.2) |
| `loom peers` | 0.585 (0.522–0.909) | 0.570 (0.537–0.684) | 102.7 (101.1–106.7) | 105.5 (104.6–106.8) |
| `loom lint-limits` | 0.726 (0.646–0.924) | 0.721 (0.632–0.855) | 247.9 (223.9–256.3) | 250.3 (221.5–259.8) |
| `fabric status` | 0.464 (0.375–0.588) | 0.468 (0.374–0.575) | 177.6 (141.3–178.0) | 180.3 (143.8–181.0) |

- Every command exited 0 and started as many processes with either build.
- Peak memory reads 2 to 5 MB higher with the new build, past the limit of 5 % for the first five commands.
  The new binary is 20 KB smaller,
  and all that `version` ran of the changed code was filling the old table at start, which the new build no longer does.
  [cuts-plan-weaver](cuts-plan-weaver.md) saw the same rise in one series and not in its second, with the same builds.
  So the rise is not held to come from the cut, but no second series was run here to test that.
