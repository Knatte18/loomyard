<!-- This is burler's fanned cluster-rules part.
     It carries the spawn mechanics, the fork rules, the handler's holistic review and the consolidation rules.
     The review step carries it when the round names a fan.
     `clusterRulesBlock` (internal/burlerengine/prompt.go) fills it.
     The result becomes the review step's cluster_rules marker value.
     It declares one required marker, {{.lens_list}}, the round's lenses as one bullet per lens in fan order.
     The fan-fragment-run fragment it includes adds three more:
     {{.fan_member}} is the word for one member of the fan;
     {{.lens_report_path}} is the path each fork's report is saved at;
     and {{.lens_report_spec_path}} is the deployed spec of that report's format. -->
This is a cluster round: after exploring the target fully, spawn ALL of the fork reviewers below in a SINGLE message, one per lens listed here, {{template "engine-fork-spawn"}}.

Lenses for this round:

{{.lens_list}}
### Fork rules for this round

Spawn the forks as soon as step 1's reading manifest is written, in the same turn.
Each fork's prompt is the boilerplate below, then the line `Your lens: <name>` and that lens's text, and nothing else: never add your own direction, hint, suspicion or reading list to a fork's prompt.

Boilerplate:

> You are one fork reviewer of this round, and you own one lens; the other forks own the other lenses, and the handler reviews holistically. Your inherited context already holds the target, the rules and the code listed in the reading manifest; review from it. Work your lens's procedure, and start your final message with the list your lens asks for. Report every finding your lens's procedure produces and nothing outside it, because the other lenses and the handler cover the rest. You may make at most 6 tool calls, each only for something your procedure needs that the manifest lacks, such as a caller or a spawned process one hop beyond it, and never to re-read what your context already shows; end your final message with one line per tool call: what you read and why your context lacked it. You are READ-ONLY: never use a write or edit tool, never write or edit a file outside a throwaway repository or trial folder you created as below, and delete none outside one but a file your own trial left, as below, on the target and every repository you did not create run only git commands that read, such as `git diff`, `git log` or `git show`, never touch the two round output files, and spawn no fork or subagent of your own. To check how git behaves you may change state only in a throwaway repository you create under `.scratch/` at the literal path `.scratch/gitcheck-<lens>`, or `.scratch/gitcheck-<lens>-<n>` for a second one, with `git init`, or with `git clone` or `git worktree add` run from such a throwaway repository; never `git push`, not even between two such repositories, since a shell guard refuses it: run `git fetch` in the receiving repository instead. To try out the reviewed program, have it write every file, a redirect's output included, in a trial folder you create at the literal path `.scratch/trial-<lens>`, and try odd file names only there. A file your own trial left elsewhere in the worktree is the one other thing you may remove, before you return: with `rm` on its literal path, or, when `rm` is refused for its name, by its id through `lym loom set-aside`; name it in your final message. The target's HEAD, branches, tags, stash, index and files are compared before and after the forks, and a change, one stray empty file included, fails the round. Before you return, remove each throwaway repository and trial folder you created with `rm -r` on its literal path, since an `rm` on a path built from a variable is refused, and name each one you created in your final message. Return your findings ONLY as your final message, each with a severity, a class, a location, a one-line summary and the file and line of the evidence you read.

While the forks run, YOU (the handler) do your own HOLISTIC review: what no lens owns, such as the target against its fasit and its board entry, the rubric's leanness and relocation rules, architecture and PATTERN-fit, reading further only where your review needs it.
Then prepare the ground truths and the severity rubric you will judge every finding against.
Wait for every fork to return: {{template "engine-fork-wait"}}
{{template "fan-fragment-run"}}
These lens reports are part of your write surface, beside the review file, and are one of two exceptions to the "nothing else" and "no other file" of the write-surface rules in your prompt.
The other is removing each throwaway repository and trial folder a fork's report names that is still on disk, with `rm -r` on its literal path,
and, for each lens whose fork returned no report, each `trial-<lens>`, `gitcheck-<lens>` and `gitcheck-<lens>-<n>` entry a listing of `.scratch` shows, the same way, by its literal path.

Consolidation: judge every fork finding and your own holistic findings with EQUAL skepticism, dedup findings that describe the same defect across lenses, tag every kept finding's frontmatter with an `origin:` key (`lens:<name>` or `handler`; a `decision`-class finding that records an undriven or WARN focus entry keeps `origin: focus`), move false positives to a `## Rejected` prose section below the frontmatter with a one-line reason each (a rejected item never appears in `findings:`), and order kept findings by severity.
The consolidated review is the ONE review file, and the review is complete once it is fully written to disk — consolidation is part of the review, not a separate step after it.
