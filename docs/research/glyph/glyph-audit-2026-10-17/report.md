# Webster fork read audit

```yaml
date: 2026-10-17
commit: 9ab148898
by: Claude Opus 5.5
status: acted-on
outcome: >-
  the Webster kick-start pack was removed in every layout,
  since no layout lowered exploration against no pack;
  glyphs stay in plans and plan gates (`c4ef8c0cd`).
```

The fourth glyph use audit, a follow-up to [glyph-audit-2026-10-15](../glyph-audit-2026-10-15/report.md),
and the first on the per-card pack layout (arm `card`: a fork fetches each card's pack with `lyx loom card-pack`),
the default since `aa925bdcc`.
The summary is the audit agent's, written down by the orch from its returned text;
everything from "Generated" on is the pooled tables of the output of `tools/forkaudit/forkaudit.sh`.
Commit `81f3798b9` last held the whole output, under `docs/research/glyph/glyph-audit-2026-10-17/`.

## Summary

### Sample

- Card arm: 90 forks, 26 runs, 199 cards, started 2026-10-15 12:20Z to 2026-10-17 12:06Z.
- Five forks fell in arm `none` (their prompts match no marker row) and are left out.
- `pf` and `raf` are from the 2026-10-15 report: 24 forks, 10 runs, 93 cards and 31 forks, 14 runs, 134 cards.

### Comparison

Medians per card unless noted.

| Metric | card | pf | raf |
| --- | --- | --- | --- |
| Net calls before first edit | 4 | 8.5 | 8 |
| First work turn with 3+ parallel calls | 41% | 29% | 52% |
| Turns | 24 | 19.5 | 15 |
| Output tokens | 19.7k | 16.0k | 12.6k |
| Cache read | 3.39M | 3.14M | 2.50M |
| Net exploration calls | 7 | 4.8 | 5.8 |
| Spans reached before first edit | 52% | 24% | 17% |
| Forks reaching at least half their spans before first edit | 46 of 87 | 6 of 24 | 3 of 31 |

The card arm's parallel figure counts card-file reads, not span reads,
and its "spans reached" counts spans read after the `card-pack` call listing them and before the next edit,
so both rows compare loosely.

### Pack correctness

First `card-pack` call per fork, resolved at batch start:
1680 spans, 1620 correct, 41 correct as declaration only, 0 stale, wrong or missing file, 19 with no tree to check against.
Spans from later `card-pack` calls are not graded, so drift during a batch is still unmeasured.

### Missed files

873 of 4281 edits (20%) went to files with no span, against 18% (`pf`) and 27% (`raf`).
Three forks had no spans at all, among them a creel-core fork whose 81 edits all went to no-span files.
Only the first `card-pack` call is graded, so files a later card's pack covered count as missed:
20% is an upper bound (open finding from `aa925bdcc`).

### Verdict

Card forks fetch their pack and read about half its spans before their first edit,
against a quarter or less in the older arms, and they start editing after half as many calls.
The pack is correct at batch start.
About a fifth of edits still go to files with no span, likely overstated by the later-card grading gap.
Cost per card is higher than both older arms, but those were measured on different tasks,
so this sample cannot separate layout from workload.
Too small or not measured: the cost difference, the parallelism difference (different metric),
the effect of the two open tool findings, mid-batch drift, anything per run type;
90 forks from 26 runs, several of them large, with no significance test.

Generated: 2026-10-17T13:39:49Z

- Arguments: `--since 2026-10-15\ 14:10 --pack-check --plan --out /home/knatte/Code/loomyard-LYXHUB/loomyard/.scratch/fork-audit-4/report.md --work /home/knatte/Code/loomyard-LYXHUB/loomyard/.scratch/fork-audit-4/work `
- Projects: `/home/knatte/.claude/projects`
- Hub: `/home/knatte/Code/loomyard-LYXHUB`
- Work: `/home/knatte/Code/loomyard-LYXHUB/loomyard/.scratch/fork-audit-4/work`
- Records: `/home/knatte/Code/loomyard-LYXHUB/loomyard-weft`
- Code: `/home/knatte/Code/loomyard-LYXHUB/loomyard`
- Candidates found: 643
- Transcripts holding the job heading: 96
- Forks kept: 95
- Transcript lines dropped as unparsable: 0

## Samples

| arm | forks | runs | cards | cross-checked |
| --- | --- | --- | --- | --- |
| card | 90 | 26 | 199 | 0 |
| none | 5 | 5 | 10 | 0 |

Arms with no forks: file, raf, inline, unknown.

## Pack use

| metric | card | none |
| --- | --- | --- |
| pack file opened | 0 of 90 | n/a |
| pack read in assistant turn, median | n/a | n/a |
| pack read before the first edit | 0 of 90 | n/a |
| distinct spans per fork, median | 22 | n/a |
| distinct spans per card, median | 12 | n/a |
| spans reached before the first edit, strict share, median | 52% (n=87) | n/a |
| spans reached before the first edit, strict share, pooled | 41% (n=87) | n/a |
| span files touched before the first edit, file-level share, median | 54% (n=87) | n/a |
| span files touched before the first edit, file-level share, pooled | 44% (n=87) | n/a |
| spans reached in the first work turn, strict share, pooled | n/a | n/a |
| spans reached in the first work turn, file-level share, pooled | n/a | n/a |
| forks reaching half their spans (strict) before the first edit | 46 of 87 (n=87) | n/a |

Card arm: a span counts as reached when read after the card-pack call that lists it and before the next edit; the other arms count a span read before the batch's first edit, and the card arm has no first-work-turn share because that turn reads card files only.

## Arm comparison

| metric | card | none |
| --- | --- | --- |
| exploration calls, raw, median per card | 7.67 | 4 |
| exploration calls, raw, pooled per card | 7.35 | 3.7 |
| exploration calls, net, median per card | 7 | 4 |
| exploration calls, net, pooled per card | 6.71 | 3.7 |
| whole-file reads, raw, median per card | 2.5 | 2 |
| whole-file reads, raw, pooled per card | 2.65 | 1.9 |
| whole-file reads, net, median per card | 2.5 | 2 |
| whole-file reads, net, pooled per card | 2.65 | 1.9 |
| partial reads, median per card | 9.75 | 2 |
| partial reads, pooled per card | 11.13 | 5.7 |
| greps, median per card | 8.18 | 2.33 |
| greps, pooled per card | 8.76 | 5.8 |
| member greps, median per card | 5 | 1 |
| member greps, pooled per card | 5.71 | 2.8 |
| quarry lookups, median per card | 0 | 0 |
| quarry lookups, pooled per card | 0 | 0 |
| calls before the first edit, net, median per card | 4 | 2.33 |
| calls before the first edit, net, pooled per card | 3.4 | 2.6 |
| turns, median per card | 24 | 15 |
| turns, pooled per card | 22.63 | 16.3 |
| output tokens, median per card | 19735.5 | 3639 |
| output tokens, pooled per card | 18853.97 | 9275.1 |
| fresh input tokens, median per card | 63342.5 | 14047 |
| fresh input tokens, pooled per card | 54939.41 | 30069.7 |
| cache reads, median per card | 3385911 | 1306844 |
| cache reads, pooled per card | 3494698.65 | 2223344.5 |
| forks with 3+ parallel calls in the first work turn, share | 41% | 20% |

Card arm: the first work turn reads card files only, so its share of forks with 3+ parallel calls counts card-file reads, not span reads; the other arms' first work turn holds their span reads.

## Exploration quartiles

| arm | n | min | q1 | median | q3 | max |
| --- | --- | --- | --- | --- | --- | --- |
| card | 90 | 2.25 | 5.5 | 7 | 8.67 | 18 |
| none | 5 | 1.75 | 3.33 | 4 | 7 | 9 |

## Pack correctness at batch start

Card arm: its spans here come from its first card-pack call only, resolved at the batch's start; spans from later calls are resolved against edited trees and are not graded, so the count is below its distinct spans under Pack use.

### Span entries by class, pooled per arm

| arm | forks | spans | correct | correct-decl | stale | wrong | nofile | notree | unchecked |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| card | 90 | 1680 | 1620 | 41 | 0 | 0 | 0 | 19 | 0 |
| none | 5 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |

### Missed files by arm

Files a fork edited, wrote or read that its pack gave no span for, split by whether they existed at the batch's start.

| arm | missed files | existed | absent | unknown |
| --- | --- | --- | --- | --- |
| card | 528 | 342 | 86 | 100 |
| none | 36 | 36 | 0 | 0 |

## Plan glyph use

### Reference kinds per card, median

| kind | card | none |
| --- | --- | --- |
| glyph references | 10 | 12.5 |
| plan: handles | 0 | 0 |
| bare files | 1 | 1 |
| bare directories | 0 | 0 |

### Plan writers, per arm

| metric | card | none |
| --- | --- | --- |
| plan writers | 11 | 2 |
| quarry calls, pooled | 47 | 9 |
| quarry calls, median per writer | 3 | 4.5 |
| greps, pooled | 467 | 125 |
| greps, median per writer | 34 | 62.5 |
| reads, pooled | 579 | 165 |
| reads, median per writer | 44 | 82.5 |

### Runs not counted

- run card-own-entry-edit: no plan-writer session found
- run creel-cli-output-fixes: no plan-writer session found
- run creel-sandbox-suite: no plan-writer session found
- run discussion-relevant-list: no plan-writer session found
- run engine-config-seams: no plan-writer session found
- run engine-registry: no plan-writer session found
- run engine-usage-readers: no plan-writer session found
- run fan-prompt-tuning: no plan-writer session found
- run lighter-test-rules: no plan-writer session found
- run orch-intake-fork: no plan-writer session found
- run orch-role-stencil-fixes: no plan-writer session found
- run pr-gate-run-identity: no plan-writer session found
- run reed-add-parentless-placement: no plan-writer session found
- run shuttle-open-permission: no plan-writer session found
- run sibling-overlap-check: no plan-writer session found
- run viewer-off-shell: no plan-writer session found
