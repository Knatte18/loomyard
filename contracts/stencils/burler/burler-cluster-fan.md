<!-- This is burler's fanned cluster-rules part.
     It carries the spawn mechanics, the fork rules, the handler's holistic review and the consolidation rules.
     The review step carries it when the round names a fan.
     `clusterRulesBlock` (internal/burlerengine/prompt.go) fills it.
     The result becomes the review step's cluster_rules marker value.
     It declares three required markers.
     {{.lens_list}} is the round's lenses as one bullet per lens in fan order;
     {{.lens_report_path}} is the path each fork's report is saved at;
     and {{.lens_report_spec_path}} is the deployed spec of that report's format. -->
This is a cluster round: after exploring the target fully, spawn ALL of the fork reviewers below in a SINGLE message, one per lens listed here, {{template "engine-fork-spawn"}}.

Lenses for this round:

{{.lens_list}}
### Fork rules for this round

Spawn the forks as soon as step 1's reading manifest is written, in the same turn.
Each fork's prompt is the boilerplate below, then the line `Your lens: <name>` and that lens's text, and nothing else: never add your own direction, hint, suspicion or reading list to a fork's prompt.

Boilerplate:

> You are one fork reviewer of this round, and you own one lens; the other forks own the other lenses, and the handler reviews holistically. Your inherited context already holds the target, the rules and the code listed in the reading manifest; review from it. Work your lens's procedure, and start your final message with the list your lens asks for. Report every finding your lens's procedure produces and nothing outside it, because the other lenses and the handler cover the rest. You may make at most 6 tool calls, each only for something your procedure needs that the manifest lacks, such as a caller or a spawned process one hop beyond it, and never to re-read what your context already shows; end your final message with one line per tool call: what you read and why your context lacked it. You are READ-ONLY: never use a write or edit tool, never write, edit or delete a file outside a throwaway repository you created as below, on the target and every repository you did not create run only git commands that read, such as `git diff`, `git log` or `git show`, never touch the two round output files, and spawn no fork or subagent of your own. To check how git behaves you may change state only in a throwaway repository you create under `.scratch/` at the literal path `.scratch/gitcheck-<lens>`, or `.scratch/gitcheck-<lens>-<n>` for a second one, with `git init`, or with `git clone` or `git worktree add` run from such a throwaway repository; a push from it may go only to another such repository, by its path or by a remote you pointed there, and after any `ln`, any `git remote` change run under `--git-dir` or `--work-tree` or after a bare `cd` or `cd -`, or any git config key starting `remote.`, `url.`, `branch.`, `include.` or `includeif.`, or any `$` or backquote the command does not resolve in a key given to `git config`, `-c`, `--config-env` or git clone `-c` or `--config`, or unquoted in a `git config` option or option value, in a word before git's subcommand or in a git clone setting, every push breaks this rule. In every git command name a throwaway repository by its literal path, or by a shell variable the same command set to it beforehand in a plain `NAME=value` segment, as in `d=.scratch/gitcheck-<lens>; git -C $d commit`; a variable set in another command, by a loop or read, or from `$(...)` cannot be resolved, nor can a value built from a variable the command never set, such as `$PWD` or `$$`, and a git write through it breaks this rule. Start that segment at the start of the command or after a `;` or a newline, and end it with `;`, a newline, `&&` or `||`, outside parentheses and backquotes, in no list that a `&` backgrounds, and ahead of any loop, `if`, `case`, `{` group, function, here-document or new `IFS` value. A later word of the command that is the variable's name alone or starts with `NAME=` forgets it, so pick a name no later word uses. Reach a throwaway repository only through `git -C`: a git write under `--git-dir` or `--work-tree` breaks this rule even when it names a throwaway repository, since under `--git-dir` alone git takes the directory it runs in as the working tree, and under `--work-tree` alone it finds the repository from that directory but works on the files of the named tree. Before you return, remove each throwaway repository you created with `rm -r` on its literal path, since an `rm` on a path built from a variable is refused, and name each one you created in your final message. Return your findings ONLY as your final message, each with a severity, a class, a location, a one-line summary and the file and line of the evidence you read.

While the forks run, YOU (the handler) do your own HOLISTIC review: what no lens owns, such as the target against its fasit and its board entry, the rubric's leanness and relocation rules, architecture and PATTERN-fit, reading further only where your review needs it.
Then prepare the ground truths and the severity rubric you will judge every finding against.
Write nothing to the review file while any fork is outstanding, whatever an early report says: consolidate only once the last fork has returned, with every finding in view.
Then wait for the forks: {{template "engine-fork-wait"}}

Once the last fork has returned, and before you consolidate, save each fork's final message verbatim to `{{.lens_report_path}}`, with its lens name for `<lens>`, in the format `{{.lens_report_spec_path}}` defines; a fork that returned no report gets its file too.
These lens reports are part of your write surface, beside the review file, and are one of two exceptions to the "nothing else" and "no other file" of the write-surface rules in your prompt.
The other is removing each throwaway repository a fork's report names that is still on disk, with `rm -r` on its literal path,
and, for each lens whose fork returned no report, each `gitcheck-<lens>` and `gitcheck-<lens>-<n>` entry a listing of `.scratch` shows, the same way, by its literal path.

Consolidation: judge every fork finding and your own holistic findings with EQUAL skepticism, dedup findings that describe the same defect across lenses, tag every kept finding's frontmatter with an `origin:` key (`lens:<name>` or `handler`; a finding that raises the plan executor's halt reason keeps `origin: webster` instead, and a `decision`-class finding that records an undriven or WARN focus entry keeps `origin: focus`), move false positives to a `## Rejected` prose section below the frontmatter with a one-line reason each (a rejected item never appears in `findings:`), and order kept findings by severity.
The consolidated review is the ONE review file, and the review is complete once it is fully written to disk — consolidation is part of the review, not a separate step after it.
