# Brief: match lens findings across the forks of one fan

The instructions each judging agent worked from, with its run directory written as `<runs>`.
A judge reads the records of a few runs, writes one TSV per run, and `items.tsv` is those TSVs joined.

You judge, for a few runs, which findings each lens fork raised,
which of them other forks of the same fan also raised, and which findings survived.
You only read files and write one TSV per run.

## Where the files are

Each run is unpacked at `<runs>/<slug>/_lym/` by `unpack-runs.sh`.
List the run's files first. Every fan below appears in a run only where its files exist.

| Fan | Lens files (one per fork) | What merges and judges them |
|---|---|---|
| `review-code` | `reviews/code*/round-<n>-review.lens-<lens>.md` | `round-<n>-review.md` (front matter `findings:` with `origin:`, plus `## Rejected`), `round-<n>-fixer-report.md` (`dispositions:`), the next round's `round-<n+1>-review.md` (`prior:` statuses), `round-<n>-bouncer-verdict.md`, `round-<n>-bouncer-ledger.md`, and `shed/<slug>/arbiter/attempt-*/verdict.yaml` |
| `review-plan` | `reviews/plan/round-<n>-review.lens-<lens>.md` | as `review-code`, in `reviews/plan/` |
| `review-discussion` | `reviews/discussion/round-<n>-review.lens-<lens>.md` | as `review-code`, in `reviews/discussion/` |
| `fix-code`, `fix-plan`, `fix-discussion` | `reviews/<perch>/round-<n>-fixer-report.lens-<lens>.md` | the same round's `round-<n>-fixer-report.md`, its `## Self-check` section, which says what the fixer did with each lens finding |
| `twill-discussion` | `discussion/support-log.lens-<lens>.md` | `discussion/support-log.md`, its lens-review turn, which lists each merged item with the lenses that raised it and its disposition |
| `twill-plan` | `plan/lens-review.lens-<lens>.md` | `plan/lens-review.md`, which lists each merged item with the lenses that raised it and its disposition |

A `reviews/code-<timestamp>/` directory is an archived earlier code review of the same run:
treat it as its own perch, with the directory name as the perch.
A round whose directory holds no lens file for a fan ran solo for that fan: skip it.

## What to produce

For each fan round, one review round, one fixer round or one twill lens review,
list the distinct findings, one row each.
A distinct finding is one defect:
two lens findings that name the same defect, at the same place or with the same fix, are one item,
even when worded differently.
Two findings at the same place with different defects are two items.
Read every lens file of the round in full, then the merging file, and match by meaning, not by wording.

For a review fan the items are every finding of the consolidated `round-<n>-review.md`,
and every lens finding the handler dropped:
its `## Rejected` list, or a lens finding that appears nowhere in the consolidated review.
For a consolidated finding, list every lens whose own lens file raised the same defect, not only its `origin`.
A consolidated finding whose origin is `handler` (or that no lens file raised) has lenses `-`.

For a fix fan the items are the distinct findings the fix-lens files raised;
a lens file that says "no findings" adds none.
For a twill fan the items are the lines of the merged lens-review list;
take the lens names from the line, and check one or two against the lens files when a line is unclear.

## Survival

`survived` is `yes` or `no`, by these rules, and `fate` is one short word naming why:

- Review fans:
  - `yes`: the consolidated review kept it and the fixer fixed it (`fixed`, `fixed-differently`),
    or an arbiter or bouncer carried it as valid:
    ruled in scope, carried to a later round as still open, or deferred to the parent as a real question.
    Fates: `fixed`, `fixed-differently`, `ruled-in`, `carried`, `deferred`.
  - `no`: the handler rejected it or folded it as not a defect (`rejected`),
    the fixer disputed it and the next round's `prior:` or the bouncer accepted the dispute (`dispute-upheld`),
    or an arbiter ruled it out (`ruled-out`).
  - A lens finding the handler merged into another consolidated finding is not its own item:
    add its lens to that finding's lens list.
  - A finding from the run's last round with no fixer report:
    judge `yes` with fate `open-at-end` when the round kept it, else `no`.
- Fix fans: `yes` when the fixer changed something for it (`fixed`);
  `no` when the fixer rejected or disputed it, or did nothing (`rejected`).
- Twill fans: `yes` for fixed, fixed differently, partly fixed or recorded for the parent (`fixed`);
  `no` for rejected or disputed (`rejected`).

`severity` is the final severity:
the bouncer's relabel where it gave one, else the consolidated review's, else the lens's own; `-` when none is given.

## Output

One TSV per run, with this header line and one row per item:

```
run	fan	perch	round	item	lenses	severity	survived	fate	summary
```

- `run`: the slug. `fan`: one of the fan names above.
- `perch`: `code`, `plan`, `discussion` or the timestamped code directory name.
- `round`: the round number; twill fans have `1`.
- `item`: the consolidated id (`F3`) for a review fan's kept finding,
  `R1`, `R2`, ... for its dropped lens findings, and `X1`, `X2`, ... for fix and twill items.
- `lenses`: the lenses that raised it, comma-separated, sorted, no spaces; `-` for none.
- `summary`: at most 15 words naming the defect; no tab characters.

Also add one row per lens fork that raised nothing in its round, so a fork with no finding is counted:
`item` set to `none`, `lenses` set to that one lens, and `-` in severity, survived and fate.

When a file is missing or a round is unclear, still write what you can,
and add a row with `item` set to `note` and the problem in `summary`.
