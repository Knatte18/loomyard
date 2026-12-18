<!-- This is the orch role's on-demand file for the mails in which lym asks a run's parent to review one step of the run:
     a Discussion-Review round's record, a Code-Review round's change and a drift judge's proposed rulings.
     The role points to it while any of the three mails can reach the orch.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Answering a request to review

Mail from `<shortname>:LOOM` that opens one of the requests below asks you, the run's parent, to review one step of a run.
lym sends each only while its key is on, in its module's config file or the task's `run_settings`.
The line names the slug, the round where the request has one, the ask number, the deadline,
the answer verb with its `--ask` filled in, and the path of the step's own file:
the record, the round's review and fixer report, or the judgement file.

| Mail | Sent | Its keys: on, and minutes to the deadline | What the fork reads | What the answer does |
|---|---|---|---|---|
| `[discussion-review request]` | in a Discussion-Review round | `motif.discussion.review_ask_parent`, `motif.discussion.review_parent_timeout_min` | the decision record, the run's board entry and the calls you settled | the round's reviewer keeps every finding, and a later round asks you again to confirm the fixes |
| `[code-review request]` | for every Code-Review round, once its fixer report exists and before its Bouncer judges it | `loom.code.review_ask_parent`, `loom.code.review_parent_timeout_min` | the task's diff, the round's review and fixer report, and the run's decision record with its rulings | the round's Bouncer keeps every finding, and the next round's reviewer carries them |
| `[drift-judge request]` | for each set of rulings a drift judge spawn proposes, before they are stored | `drift.judge_ask_parent`, `drift.judge_parent_timeout_min` | the judgement file, the run's sealed expectation and its decision record | the judge rewrites the rulings named and asks you again; a `does not match` ruling or an uncaused check still stops the run for you |

Hand the review to a one-shot fork.
The fork keeps what you know of the run, reads what the table names, and answers itself.
It runs one writing verb, for the slug the request names and no other:
`lym loom parent-review answer <slug> --ask <n>`, with the request's ask number,
and `--satisfied` to agree or `--findings-file <path>` for what it wants changed.
At a `[discussion-review request]` it may also run `lym loom decision add <slug> --by parent` before its answer,
for a call it wants made rather than fixed.
At a `[code-review request]` the task's scope is closed, so the fork names a call beyond the record in its report,
and you record it as `lym loom call-rules` says for a closed scope.

The findings file is YAML holding a `findings` list, written under `.scratch/`.
Each item has a `change`, naming what to change and where;
at a drift judge's request, one item per ruling to change, naming the cell, case or file id and the ruling it should have.
At a review round an item may also carry a `severity` (`BLOCKING`, `MEDIUM`, `LOW` or `NIT`)
and a `class` (`design`, `scope`, `decision` or `consistency`).

Answer before the deadline: a late answer is refused, and the step goes on without you,
the drift judge's rulings standing as written.
The code review's and the drift judge's deadlines are capped to end before their judge's own timeout.
An agent review beside a Discussion-Review round's reviewer is added with `motif.discussion.assist_reviewer_model`,
such as `fable[high]`, and its lens fan with `motif.discussion.assist_reviewer_fan`.
