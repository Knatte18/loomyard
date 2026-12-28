# Measured: the hand-written readers of code fences and record sections

```yaml
date: 2026-12-28
commit: 23514935b
by: cuts-record-parsers, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-record-parsers | 23514935b, e5a1eff5c | 40,335 → 40,349 | 56,879 → 56,859 | 54,660 → 54,643 | 779.3 → 793.0 | 56.6 → 86.8 | 104,143 → 104,148 | none over the limit | `loom lint-limits` 285.2 → 252.0 MB, not from the cut, see Spread | none | 9.8 to 20.5 | 14 more tests, the new table of fence rules. No other figure moved because of the cut. The other reason: one answer to what is a code block: today an example in a record can be read as a heading. |

## Tests that are gone

- `TestLeafInvariant_StandardLibraryOnly`: the one of `internal/claudeimports` is renamed `TestLeafInvariant_AllowlistOnly`,
  since the package now imports `internal/codefence` besides the standard library.

The other 14 new names are `TestBlocksFollowMarkdownsFenceRules` of `internal/codefence` and its 13 cases.

## Spread

Gate calls:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798447728369324488-2384404 | before | 23514935b | 740.7 | 99.6 | not read | not read | 39,125 | red, void |
| 1798447843471072038-2400963 | before | 23514935b | 779.3 | 56.6 | 56,879 | 54,660 | 40,335 | green |
| 1798448370856645552-2496605 | after | e5a1eff5c | 793.0 | 86.8 | 56,859 | 54,643 | 40,349 | green |

The void call failed `TestFarmListenAuthenticatesTheFarm` of `internal/gatecli`, which timed out, on the code before the cut.
It ran fewer tests than the others and is no figure.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.027 (0.025–0.051) | 0.027 (0.021–0.040) | 42.0 (40.6–43.0) | 42.3 (41.1–43.0) |
| `--help` | 0.024 (0.022–0.033) | 0.026 (0.022–0.035) | 40.3 (39.7–41.3) | 41.2 (40.3–42.0) |
| `board list` | 0.374 (0.326–0.424) | 0.356 (0.314–0.538) | 48.1 (46.2–49.5) | 48.0 (47.1–48.8) |
| `config gate --resolved` | 0.047 (0.039–0.052) | 0.045 (0.035–0.059) | 43.4 (42.3–44.5) | 43.6 (42.4–44.5) |
| `quarry toc internal/gatecli` | 0.869 (0.765–0.916) | 0.844 (0.762–0.896) | 79.4 (73.9–82.8) | 80.0 (74.0–84.0) |
| `loom peers` | 0.732 (0.659–0.976) | 0.742 (0.656–0.917) | 102.4 (101.1–103.6) | 102.6 (101.8–109.1) |
| `loom lint-limits` | 0.901 (0.826–1.025) | 0.870 (0.792–1.105) | 285.2 (212.2–305.9) | 252.0 (208.5–307.1) |
| `fabric status` | 0.483 (0.440–0.606) | 0.471 (0.397–0.573) | 177.9 (177.3–179.0) | 178.0 (141.5–179.4) |

- Every command exited 0 and started as many processes with either build.
- The median peak memory of `loom lint-limits` fell by 12 %, past the limit of 5 %, but its runs spread over about 95 MB with either build
  and cover nearly the same range.
  It is taken for chance; no second series was run to test that.
