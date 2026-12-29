# The overview's opening and `lym loom --help`

```yaml
date: 2026-11-29
commit: 3630becca
by: overview-and-loom-help-stale, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  both texts were corrected (`9fdace8a4`, `overview-and-loom-help-stale`),
  and the items left unchanged were fixed after (`271c9e0a9`, `stale-overview-help-leftovers`).
```

What in the opening of [`docs/architecture/overview.md`](../architecture/overview.md) and in the `lym loom --help` text no longer matched the code, and what replaced it.
Checked on 2026-11-29 against the README, the recipe files and the overview's module sections.

## Stale statements

| The text said | What holds |
|---|---|
| Overview opening: Loomyard is a toolkit of one-shot CLI modules. | It is a multi-agent orchestration system that takes a task to a merged change, driven by `lym`. |
| Overview opening and principle 3: there is no daemon, and a future reed daemon is the one exception. | Background processes such as dobby and the creel daemon run beside the one-shot commands. |
| Overview opening and principle 1: orchestration comes last, and mill orchestrates for now. | loom and dobby orchestrate Loomyard's own runs. |
| Overview opening: Loomyard is intended to replace Millhouse in the long term. | Loomyard grew out of Millhouse. |
| `lym loom --help`: a two-row preflight comes first, then Discussion. | In `tapestry`, Discussion and its review run before `Preflight`. |
| `lym loom --help`: Discussion, Plan and Webster are each followed by their review. | The code review follows `Parent-Align`, which follows `Webster`. |
| `lym loom --help`: a `Publish` row precedes `Finalize`. | No recipe holds `Publish`; `PR-Review` precedes `Finalize`. |
| `lym loom --help`: a review loops until it approves or escalates. | A spent round budget lets the run go on or halts it, by the open findings. |
| `lym loom --help`: the one list of rows. | The rows come from the recipe the run's seed records. |

The help text names the main steps of `tapestry` and leaves out its drift and plan-split rows,
which are skipped unless their settings turn them on.

## Not changed

These were seen outside the two texts and are left as they are:

- The overview's execution-stack section says shuttle runs Claude and that another engine is no priority, while Codex is a registered engine.
- `lym loom run --help` lists the rows that spawn an agent and leaves out `Webster`.
- `lym --help` calls `lym` the CLI for a task tracker.
- Comments in `internal/loomcli` and `internal/shedrecipe` still name a `Publish` row.
