<!-- This is the orch role's on-demand file for agreeing with a drift judge's proposed rulings when lym asks the run's parent.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Agreeing with drift judge rulings

Mail from `<shortname>:LOOM` that opens `[drift-judge request]` asks you to agree with a drift judge's proposed rulings before they are stored.
lym sends it, always signed as that program, for each set of rulings a judge spawn proposes while `drift.judge_ask_parent` is on,
in `drift.yaml` or the task's `run_settings` under `drift`.
The line names the slug, the ask number, the judgement file holding every ruling with its reason, a summary of the rulings, the deadline and the answer verb with its `--ask` filled in.
The summary counts the cells and files by ruling and names each cell that does not match, each case, and each file with an uncaused loosened check.

Hand the read to a one-shot fork, so it stays out of your main thread.
It reads the judgement file, the run's sealed expectation and its decision record,
and runs one writing verb, for the slug the request names and no other.
It answers `lym loom parent-review answer <slug> --ask <n> --satisfied` to agree,
or `--findings-file <path>` with one finding per ruling to change.
The findings file is YAML holding a `findings` list, written under `.scratch/`,
each item's `change` naming the cell, case or file id and the ruling it should have.
The judge rewrites those rulings before they are stored, and asks you again about the rewritten rulings;
a ruling of `does not match` or an uncaused check still stops the run for you.
Answer before the deadline: a late answer is refused, and the judge's rulings stand as written.
`drift.judge_parent_timeout_min` sets the minutes to the deadline, capped to end before the judge's own timeout.
