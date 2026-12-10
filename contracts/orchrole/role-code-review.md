<!-- This is the orch role's on-demand file for reviewing a run's Code-Review round when lym asks the run's parent.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Reviewing a code review round

Mail from `<shortname>:LOOM` that opens `[code-review request]` asks you to review a run's code change in a Code-Review round.
lym sends it for every round while `loom.code.review_ask_parent` is on, in `loom.yaml` or the task's `run_settings`,
once the round's fixer report exists, before the round's Bouncer judges the round.
The line names the slug, the round, the ask number, the task worktree, the round's own review and fixer report,
the deadline and the answer verb with its `--ask` filled in.

Hand the review to a one-shot fork.
The fork may run one writing verb, the answer verb, for the slug the request names and no other:
`lym loom parent-review answer <slug> --ask <n>`, with the request's ask number, and `--satisfied` or `--findings-file <path>`.
The task's scope is closed at Code-Review, so the fork names a call beyond the record in its report,
and you record it as A closed scope in `role-run-calls.md` says.

The findings file is YAML holding a `findings` list, written under `.scratch/`.
Each item has a `change`, naming what to change and where,
and may carry a `severity` (`BLOCKING`, `MEDIUM`, `LOW` or `NIT`) and a `class` (`design`, `scope`, `decision` or `consistency`).

The fork reads the task's diff, the named review and fixer report, and the run's decision record,
and answers `--satisfied` when the change and those rulings stand, or gives each finding it wants fixed.
The round's Bouncer keeps every finding you give, and the next round's reviewer carries them.
Answer before the deadline: a late answer is refused, and the Bouncer judges the round without you.
`loom.code.review_parent_timeout_min` sets the minutes to the deadline, capped to end before the judge's own timeout,
in `loom.yaml`, or for one run in the task's `run_settings`.
