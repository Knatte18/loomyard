# Plan writer audit: cost, rounds, wall time and relevant.md coverage

```yaml
date: 2026-10-24
commit: d60f0d2d9
by: unknown
status: superseded
outcome: >-
  superseded by [writer-cost-remeasure-2026-11-08](../writer-cost-remeasure-2026-11-08/report.md);
  a measurement; the re-measurement of Plan phase cost and size on 2026-11-08
  superseded its cost figures (`5c7a821ac`).
```

Audit `plan-writer-context` (A8), measured 2026-10-24 from existing data, read-only.
It asked what the loom Plan phase costs and how much of the code the Plan writer read the Discussion's `relevant.md` named.
The figures record one run on one machine and are not claiming to stay true.
Commit `81f3798b9` last held this study's tables, scripts and write-up, under `docs/research/loom/plan-writer-audit-2026-10-24/`,
and the run list it started from, under `docs/research/tokens/token-audit-2026-10-22/`.

## Cost and rounds

Means per loom run, grouped by the date of the run's seed start.
The writer is the Plan-Write session and the forks are its twill lens forks; cost is API list price.
The five-lens cut is `c62274be5`.

| group | runs | writer and forks | Plan phase | Plan rounds | Plan-Write wall min |
|---|---|---|---|---|---|
| before 10-15, solo writer | 28 | $9.08 | $9.08 | 1.32 | 40.1 |
| 10-15 to 10-19, early fan | 41 | $9.39 | $16.01 | 1.88 | 18.5 |
| 10-20 to the cut, full fan | 7 | $18.14 | $30.18 | 2.00 | 23.9 |
| after the cut, five lenses | 3 | $16.64 | $26.59 | 1.33 | 23.9 |

- The runs from 10-20 on are larger tasks than the earlier ones, so the cost rise is not only the fan.
- The solo writer's wall time is inflated by 3 respawned bugfix runs; its active time was 16.4 minutes.
  Most of those runs had no review perch.
- Its Plan phase figure is a floor, since `tools/tokencount` misses some reviewer sessions of the oldest runs.

## `relevant.md` coverage

Over 32 loom runs seeded from 10-15 to 10-22 that had a `relevant.md`, the Plan writer read 1,799 repo files,
and `relevant.md` named 510 of them (28%, and 29% without the docs).
Of the 603 files it named, the writer read 510 (85%).
The means of the per-run shares are 36% of the read files named and 85% of the named files read.

## Method

- Cost, time and sessions per segment: one `tools/tokencount` report per loom slug.
  The runs were the loom runs of the token audit of 2026-10-22, plus loom archive tags it lacked.
- Per run: Plan phase cost, Plan-Write session cost with and without its forks, fork sessions,
  Plan-Write elapsed and active time, and review rounds.
- Plan phase wall time per run: the loom `plan` column of `lyx report timing --since 2026-10-08`.
- Files read: from the transcript titled `ly:<slug>:plan`, the repo paths of `Read` calls
  and of Bash commands using `cat`, `sed`, `grep`, `rg`, `head`, `tail`, `awk`, `wc`, `nl` or `diff`.
  `_lyx/`, `.lyx/`, absolute and non-repo paths were dropped.
  Directory-wide reads and `lyx quarry` reads were not counted, so both read figures are lower bounds.
- Files named: the first backticked path of each `relevant.md` bullet at the run's archive tag;
  a named directory covers the files under it.
- "Without the docs" drops `PATTERN.md`, `CLAUDE.md`, `pattern/` and `docs/` from the read set.
- A run whose transcripts are not on the machine yields no row.
