# Blind key

Each `verdict.md` labels its two reviews A and B.
The order was drawn from the first hex digit of `sha256("sonnet-5-6-review-bench:judge:<change>")`:
`0` to `7` put the Opus review under A, `8` to `f` put it under B.

| Change | Digit | A | B |
| --- | --- | --- | --- |
| `window-test-wait-delay-short` | 1 | Opus | Sonnet |
| `cleanup-lists-emptied-runs` | c | Sonnet | Opus |
| `verify-pass-over-edited-tree` | e | Sonnet | Opus |
| `report-wake-mean-empty` | a | Sonnet | Opus |
| `drift-await-stuck-half-write` | 2 | Opus | Sonnet |
| `architecture-glossary` | 6 | Opus | Sonnet |
| `run-dir-sweep-anywhere` | 0 | Opus | Sonnet |
| `landing-old-faults` | 2 | Opus | Sonnet |
| `autorun-misses-c-followup-5a0578` | d | Sonnet | Opus |
| `python-fixture-named-test` | 3 | Opus | Sonnet |
| `rename-type-and-its-member` | 8 | Sonnet | Opus |
| `farm-nuget-stale-restore` | 2 | Opus | Sonnet |
