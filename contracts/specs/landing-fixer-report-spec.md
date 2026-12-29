# Landing fixer report spec — what the merge fixer writes when a turn ends

> **Status: Contract — pinned.** This doc pins the merge fixer's report format: what the fixer session writes at the end of a turn, and what Finalize reads from it.

## What it is

The merge fixer is the one session Finalize spawns to fix a merge or test failure inside its row.
It ends each turn by writing one report, a markdown file at the path its prompt names,
and the row reads that report to decide whether the run goes on or halts.

## Format

The first line is the verdict, exactly `verdict: fixed` or `verdict: escalate`.
Sections follow, each opened by its own `## ` heading, in this order:

- `## Parent changes` — stays empty, since the `finalize`-mode fixer judges no parent change.
- `## Fixes` — one bullet per commit the fixer made, naming the files it changed, what changed in them and why.
  The landing copies each bullet into the landing commit's message and the pull request's body,
  so write it for a reader who knows the repository but nothing of the tooling or of this session.
  Leave out the commit's hash, which a squashed landing drops.
  A later turn's report repeats an earlier turn's bullet word for word or leaves it out.
  A bullet for a commit that undoes or replaces an earlier fix says so and names the files of that fix.
- `## Conflict` — written for `escalate` only:
  the decision the fix needs and the decision record does not make, in prose.

A bullet is a line opening with `- `, with any indented lines under it.
An empty section is its heading with no bullet under it.

## Verdicts

- `fixed` — the fixer made every change the failure needed, and the row goes on to re-check.
- `escalate` — the failure's fix needs a decision the decision record does not make, which the fixer does not settle;
  the row halts with the `## Conflict` text:
  to the arbiter first on every run `lym loom` serves.
  An `escalate` report with no `## Conflict` section is invalid.

## Sole parser

`internal/landingshed` is the sole parser of the format, through `ParseFixerReport`;
consumers read only the `FixerReport` it returns.
A missing report is an error wrapping `fs.ErrNotExist`, so a caller tells a missing report from an unparseable one.
An unknown first-line verdict and an `escalate` report without its conflict are errors naming the line and this spec.
