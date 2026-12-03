# What came of each research study

```yaml
date: 2026-12-03
commit: e3f97e797
by: research-index-outcomes, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  each study's index line and report now carry an outcome line (`research-index-outcomes`).
```

An outside review read reports under `docs/research/` as LoomYard's current weaknesses,
among them findings that had been fixed since.
A report is never rewritten when the code changes, and nothing beside it said what came of it.

## What changed

- Each study has one `Outcome:` line under its report's title and the same line at the end of its entry in the [index](README.md).
  The rest of each report is unchanged.
- Studies that had no index entry got one.
- The index's introduction states the rule: the landing that acts on a study writes or rewrites its line in both places.

## What the outcomes say

Read on 2026-12-03 over the reports that existed before this one.

| Outcome | Studies |
| --- | --- |
| `open`: nothing found that acted on the study | 11 |
| `declined`: its proposal was not adopted, or its answer was to change nothing | 23 |
| Something changed, or the line says why nothing needed to | 154 |

Many lines in the last row also name a part that is still open.

## The studies the outside review cited

- [Review-setup audit](burler/review-setup-audit-2026-10-28/report.md): the review read it as review rounds feeding on the fixer's text.
  The fixer that checks its own fix with forks (`005be19f8`, `4bf8eb40b`) landed before the audit's date,
  so it is not by itself an answer to the audit.
  What landed after is the bound on later rounds (`44431fefa`):
  a new finding there must be blocking and on a file the fixes changed.
  The outcome line names both.
- [Plan writer bench](loom/plan-writer-bench-2026-11-12/report.md): the twill plan stays the default.
  A run profile can turn the plan writer's lens forks off (`b9f1e399d`).
  A solo plan followed by the same review rounds, the arm the bench did not run, is not on record.
- [Run stops](autonomy/stop-classes-2026-11-27.md): a settlement table has the driver retry known stop classes (`e0e69cc36`).
  The quiet notice still fires for the two correct waits the study names.
- The network traffic the review raised is answered by the background pusher (`b4236816a`, `3fb0787e3`),
  which pushes a target at most once per interval, so commits reach origin in clusters.
  That answer is on the run-stops line.

## How each outcome was found

Each line rests on commit messages, diffs and the current code.
A study with nothing found that acted on it reads `open`, which is not proof that nothing did.
Two lines name a change made in a hub's configuration, which this repository does not hold, and say so.
The lines were gathered topic by topic and not each re-verified by a second reader.
Every commit they cite is an ancestor of the commit that landed them.
