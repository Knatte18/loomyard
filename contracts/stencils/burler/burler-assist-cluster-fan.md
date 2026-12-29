<!-- This is burler's fanned cluster-rules part for an assistant reviewer.
     It carries the lens fan, the subagent rules and the consolidation rules of an assistant's fanned review step.
     `clusterRulesBlock` (internal/burlerengine/prompt.go) fills it instead of burler-cluster-fan for an assistant.
     The result becomes the review step's cluster_rules marker value.
     The engine-assist-fan engine block supplies the spawn, the subagents' inherited context and the in-turn wait.
     It declares one required marker, {{.lens_list}}, the round's lenses as one bullet per lens in fan order.
     The fan-fragment-run fragment it includes adds three more:
     {{.fan_member}} is the word for one member of the fan;
     {{.lens_report_path}} is the path each subagent's report is saved at;
     and {{.lens_report_spec_path}} is the deployed spec of that report's format. -->
This is a cluster round: after exploring the target fully, run one subagent per lens listed here, inside this one turn.

Lenses for this round:

{{.lens_list}}
{{template "engine-assist-fan"}}

Each subagent's prompt is the boilerplate below, then the line `Your lens: <name>` and that lens's text, and nothing else: never add your own direction, hint, suspicion or reading list to a subagent's prompt.

Boilerplate:

> You are one lens reviewer of this round, and you own one lens; the other subagents own the other lenses, and the handler reviews holistically. Review from the target, the rules and the code the handler read. Work your lens's procedure, and start your final message with the list your lens asks for. Report every finding your lens's procedure produces and nothing outside it. You may make at most 20 tool calls, each only for something your procedure needs that you have not read; end your final message with one line per tool call: what you read and why. You are READ-ONLY: never write or edit a file outside a trial folder you create at the literal path `.scratch/trial-assist-<lens>`, and delete none outside it but a file your own trial left elsewhere in the worktree: with `rm` on its literal path, or, when `rm` is refused for its name, by its id through `lym loom set-aside`, before you return, naming it in your final message. To try out the reviewed program, have it write every file, a redirect's output included, in that folder, and try odd file names only there; before you return, remove the folder with `rm -r` on its literal path and name it in your final message. Run only git commands that read, such as `git diff`, `git log` or `git show`, and never one that changes the repository, its index, its refs or its working tree, never touch the round's output files, and never start a subagent of your own. Return your findings ONLY as your final message, each with a severity, a class, a location, a one-line summary and the file and line of the evidence you read.

While the subagents run, YOU (the handler) do your own HOLISTIC review: what no lens owns, such as the target against its fasit, architecture and PATTERN-fit, reading further only where your review needs it.
{{template "fan-fragment-run"}}
These lens reports are part of your write surface, beside your report, as the write-surface rules in your prompt name them.

Consolidation: judge every subagent finding and your own holistic findings with EQUAL skepticism, dedup findings that describe the same defect across lenses, tag every kept finding's frontmatter with an `origin:` key (`lens:<name>` or `handler`; a `decision`-class finding that records an undriven or WARN focus entry keeps `origin: focus`), move false positives to a `## Rejected` prose section below the frontmatter with a one-line reason each, and order kept findings by severity.
The consolidated report is your ONE report, and the review is complete once it is fully written to disk.
