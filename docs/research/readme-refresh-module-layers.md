# README refresh

```yaml
date: 2026-11-29
commit: f64f3e70c
by: readme-refresh-module-layers, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the README was corrected (`abeb7b235`, `readme-refresh-module-layers`),
  the stale overview and help text fixed (`9fdace8a4`, `overview-and-loom-help-stale`)
  and the unverified table dropped (`e3f97e797`).
```

What in `README.md` no longer matched the code and [`docs/architecture/overview.md`](../architecture/overview.md), and what replaced it.
Checked on 2026-11-29 against the recipes, the config templates, `lym --help` and the overview.

## Stale statements

| The README said | What holds |
|---|---|
| A released run needs you only when it halts. | Under the default `beam.pull_request: review`, a landing on a GitHub repository also waits for your approval or merge, whatever `beam.autonomy` says. |
| A run that spends its review budget halts, and the orch asks you. | The judge's fix tags on the open findings settle a spent budget, and only some cases escalate. The code review by default accepts its open findings unless one is blocking. The run figure said the same and is corrected. |
| Landings go one task at a time. | Queued runs can land together as one batch under the parent branch's lock. |
| Tasks the orch labels as touching the same code run one after the other. | The orch orders overlapping tasks with `depends_on`, not with labels. |
| Codex support is under development, and creel delivery through Codex hooks is under trial. | Codex is a registered engine that a role's model setting selects, and a Codex run in a hub carries creel's hook delivery. |
| The recipes are `tapestry`, `darn`, `motif` and `sampler`. | A board task can also name `jacquard`, `raddle` or `hardener`. |
| The plugin holds the `board` skill. | `plugins/ly/skills/` holds several skills, listed in its `INDEX.md`. |

## Added

- A table of the main commands.
- How halts reach you (`beam.autonomy`) and how a landing waits on a pull request (`beam.pull_request`).
- The Slack relay, `lym hibernate request`, `lym ide` and a link to the .NET hub page.

No figure was added.

## Not checked or not changed

- The measurements table in `README.md` records past studies, and its status column was not re-verified.
- The opening of `docs/overview.md` still calls lym a set of one-shot modules with no daemon,
  with orchestration yet to come, while its module sections describe dobby, creel and the run recipes.
- `lym loom --help` still lists a `Publish` row, which the recipes no longer hold.
