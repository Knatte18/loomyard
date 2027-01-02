---
verdict: APPROVED
---

# Code review, round 1

The diff makes the change the board entry asks for, and no finding was kept.
A run enters the weekly wake mean when it holds the batten source, and counts the wakes of every source it holds.
All three lens forks returned no findings.

## Focus entries

1. **When batten is nil or present.**
   Not a defect.
   `classifyBatten` sets `row.Wakes[SourceBatten]` exactly when the run has batten snapshots, the same test `readSources` uses for `Sources[SourceBatten]`.
   A run that held batten and had no wakes counts as 0, and a run without batten stays out because its batten wakes are unknown.
   Recipe plays no part, and partial runs never reach `fillWakes`.
2. **Older runs add wakes that newer runs cannot hold.**
   Not a defect.
   Those wakes did wake the orch, so a fall that comes from their removal is a true answer to whether wakes per run fall.
   A mean over batten alone would understate the older runs.
   The entry's idea, the sources runs still have, is met for newer runs, which hold batten alone.
   The added comments state the rule accurately.
3. **Whether the tests tell the rule apart.**
   They do, worked out by hand from the fixtures.
   In the wake-mean row the chosen rule gives a mean of 2.00 over 2 runs.
   The old rule gives 3.00 over 1 run, batten wakes alone give 1.00, and letting in the run without batten gives 5/3.
   Land-ready-tasks is nil for every run, so no test can tell its inclusion apart, and no behaviour depends on it.
   The kind totals and lacking counts are still asserted.
4. **Comments and wording outside the edited lines.**
   None describes the old mean or disagrees with the new one, in `doc.go`, `weeks.go`, `markdown.go` or `internal/reportcli/cli.go`.

## Tests

`lym gate test`, with no package or tier named, passed:

- tier0 computed: 8689 discovered, 8500 passed, 0 failed, 189 skipped.
- tier0 guards: 133 passed, 0 failed.
- tier1 guards: 2 passed, 0 failed.

The run gave a time budget notice for `internal/weaverengine`, which this diff does not touch.
The two failures before the fix that `_lym/landing/summary.md` reports were checked by reasoning over the base code, not by running it.

## Rejected

- `TestRenderMarkdown` no longer renders a week whose wake mean is nil: the fix share column of the same test still checks that a nil figure renders as `no data`, through the same `formatFloat`.
- The package doc's line on parent-review and alignment reads as history: it states which records hold those sources today, which a reader needs to understand the counts of runs lacking them.
