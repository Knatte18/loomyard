# Measured: second and third copies of the JSON key merge and the file watcher

```yaml
date: 2026-12-28
commit: 457db6b53
by: cuts-json-keep-watch, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-json-keep-watch | a6c97f889, 77760cc91 | 40,416 → 40,417 | 54,704 → 54,704 | 52,499 → 52,521 | 758.5 → 643.9, not comparable | 58.1 → 307.0 | 103,618 → 103,625 | none over the limit; `board list` 3.36 → 3.24 s | none that repeated: `config gate --resolved` 44.5 → 47.7 MB in one series, 47.6 → 47.3 MB in the next | none | 30.0 to 73.2 | No figure moved. The reason is one place to fix each of two files that stood twice, and one to keep unknown JSON keys that stood three times: a mistake there drops data or misses an event. |

## Tests that are gone

- `TestARewriteKeepsTheKeysItDoesNotKnow`, its 7 subtests: `TestMergeKeepsUnknownKeys` covers the same shapes.
  The test itself stays, with one case that shows a write calls the merge.
- `TestWatchDeliversTheNamedEntriesUntilClosed`: the four watcher tests that moved to the same package cover it,
  `TestWatcher_CloseEndsChannel` now with the second `Close`.
- 8 subtests of `TestWriteJSON_KeepsUnknownKeys`: they moved to `TestMergeKeepsUnknownKeys` under the same names.
- `TestWriteJSON_KeepsUnknownKeys/a_write_of_the_value_read_back_with_a_known_field_changed_keeps_both_unknown_keys`:
  the subtest `an_indented_old_text_with_a_changed_known_field_keeps_both_unknown_keys` of `TestMergeKeepsUnknownKeys` covers it.

## Spread

- **Gate before:** call `1798410172553466178-1472643`, which `cuts-abort-guard` made on the same commit.
- **Gate after:** call `1798412423228598897-2601428`.
  An earlier one, `1798411841243684536-2308029`, is void:
  `TestSmokeProviderlessHubFlows/record-seed_resume` lost its tmux server,
  and no package of `lymnet` ran after that failure.
  The test passed in the later call on the same tree.
- **Gate CPU is not comparable.**
  The farm gave the before call 32 threads (`-p=32`) and the after call 8, and the summary line does not show it.
  The 15 % between them is therefore claimed as no effect, and the after side was not repeated to confirm it.
- **Commands:** 15 rounds of both builds in turn, and 15 more of four commands on fresh copies of both binaries.
  In the first series the median peak of every command was 2 to 9 MB higher after the change,
  which for `version`, `--help`, `board list` and `config gate --resolved` is over the limit of 5 %.
  Those four ran again on fresh copies, where the medians differ by under 1 %.
  So the binaries' content does not cause it; how the two files lay in the page cache may, but that was not tested.
  The other four commands ran in the first series only, and stay under the limit or have none.

| Command | Series | CPU s before | CPU s after | Peak MB before | Peak MB after |
|---|---|---|---|---|---|
| `board list` | 1 | 3.36 (2.64–3.51) | 3.24 (2.96–3.55) | 54 (51–55) | 57 (55–58) |
| `board list` | 2 | 3.34 (2.92–3.59) | 3.20 (2.94–3.48) | 56 (56–58) | 57 (55–58) |
| `config gate --resolved` | 2 | 0.074 (0.054–0.088) | 0.073 (0.059–0.089) | 48 (46–50) | 47 (46–49) |
| `version` | 2 | 0.046 (0.041–0.060) | 0.048 (0.035–0.070) | 46 (43–48) | 45 (43–47) |
| `--help` | 2 | 0.044 (0.034–0.059) | 0.043 (0.031–0.052) | 45 (42–46) | 44 (43–47) |

## Which way to split JSON

The merge split objects with the decoder of `encoding/json`, and the board with a scanner of its own.
Both were tried behind the shared functions, on `internal/boardengine/boardtest`, six runs each.
The first version tried differed in a second way: it also decoded each board entry on its own,
while the kept one decodes the file in one pass, as before the change.
A second series therefore changed the splitter alone:
the kept tree with the decoder behind the same two functions, against the kept tree as it is.
The decoder alone allocates more in every benchmark, so the scanner is kept.

The series ran on two machines with different thread counts:
32 for the before run, 8 for the rest of the first series and 4 for the second.

| Benchmark | Before | First series: merge's splitter, entries decoded one by one | First series: scanner, one pass, as kept | Second series: merge's splitter alone, one pass | Second series: scanner, as kept |
|---|---|---|---|---|---|
| `BenchmarkGetDuringUpsert`, allocations | 3,282–3,345 | 15,204–15,629 | 3,351–3,509 | 15,594–16,148 | 3,739–3,918 |
| `BenchmarkGetDuringUpsert`, bytes | 606,849–622,481 | 1,508,462–1,823,466 | 807,272–916,459 | 2,110,773–2,686,812 | 1,055,777–1,243,456 |
| `BenchmarkUpsertFacade/n=10`, allocations | 5,907–5,909 | 8,549–8,563 | 5,913–5,922 | 8,415–8,420 | 5,870–5,878 |
| `BenchmarkUpsertFacade/n=100`, allocations | 135,249–135,256 | 158,915–159,370 | 135,081–135,134 | 157,786–157,996 | 135,154–135,212 |
| `BenchmarkUpsertFacade/n=1000`, allocations | 10,359,095–10,359,303 | 10,594,698–10,595,582 | 10,357,377–10,358,182 | 10,577,141–10,577,605 | 10,357,782–10,358,078 |

- In the first series the kept version allocates slightly more than the before run at n=10,
  and slightly less at n=100 and n=1000.
- The figures of `BenchmarkGetDuringUpsert` hold a share of the writer that runs beside it.
  Its rise in allocations and in bytes over the before run
  may come from the writer's larger share on fewer threads, which was not tested.
- `BenchmarkGet` was not run: on the before commit it already fails with `Executeget exit 1`.
  `BenchmarkUpsertFacade`, which loads and saves a board, stands in for it, and `board list` above for its time.
