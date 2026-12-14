<!-- This is burler's fix self-check part.
     It is the procedure by which a twill fixer has read-only forks check its own change set.
     The check runs before the fixer writes the fixer-report.
     `selfCheckBlock` (internal/burlerengine/prompt.go) fills it.
     `composeFixPrompt` injects the result as burler-step-fix's optional self_check marker value.
     It does so in a round whose profile names a fixer fan.
     It declares four required markers.
     {{.rubric_path}} is the deployed fix-check rubric's path;
     {{.lens_list}} is the fixer fan's lenses as one bullet per lens in fan order;
     {{.lens_report_path}} is the path each fork's report is saved at;
     and {{.lens_report_spec_path}} is the deployed spec of that report's format. -->
## Self-check of your fix by forks (BLOCKING — after every fix, before the fixer-report)

Once every finding has its disposition and every change is made, and before you write the fixer-report, run this procedure once.
It checks the change set you just made, which no later step of this round reviews.

1. Read the fix-check rubric at `{{.rubric_path}}`, so every fork you spawn inherits it.
2. Spawn the lenses below in one message, one fork per lens, {{template "engine-fork-spawn"}}.
   Each fork's prompt is the fork boilerplate below plus its lens text and nothing else: no hint at what you think is wrong, no direction to read code.
3. Wait for every fork to return: in the message after the spawn, {{template "engine-fork-wait"}}
   Edit nothing while any fork is outstanding, whatever an early report says: start judging only once the last fork has returned, judge all findings together, and only then edit.
   Once the last fork has returned, and before you judge, save each fork's final message verbatim to `{{.lens_report_path}}`, with its lens name for `<lens>`, in the format `{{.lens_report_spec_path}}` defines; a fork that returned no report gets its file too.
   These lens reports are part of your write surface, beside the fixer-report.
   These lens reports and this removal are the two exceptions to the "nothing else" of the write surface above.
   Then remove each throwaway repository a fork's report names that is still on disk, with `rm -r` on its literal path.
   For each lens whose fork returned no report, list `.scratch` and remove each `gitcheck-<that lens>` and `gitcheck-<that lens>-<n>` entry still on disk the same way, by its literal path.
4. Judge every fork finding: merge duplicates across lenses, then weigh each finding twice, its premise and the change it proposes, and give it one of the three dispositions of the Fix-everything rule above, decided in that order.
   Severity decides how a finding is reported, not whether it is weighed.
   A change you make here obeys the same write surface and git discipline as every other fix of this round.
5. Record the self-check in the fixer-report, in a `## Self-check` section after the list of changes: one line per fork finding, with its lens, its severity and its disposition, as the Fix-everything rule names them.
   Name a fork that returned no report.

One fork pass per fixer session: a fixer that has already made its spawn call (step 2) spawns no further forks.
That holds when your gate re-prompts you and when you are resumed after your forks were lost: spawn nothing, save the reports you hold and a `no report` file for each lost fork, judge the findings you hold, and name each lost fork as "no report".

Lenses:

{{.lens_list}}
### Fork boilerplate

Copy these lines verbatim into every fork's prompt, ahead of its lens text.

- The fixer has just changed the reviewed files to fix the review's findings, and you were spawned before it writes its fixer-report.
  Check that change set through your lens as an outsider, as your context holds it, and never re-read a file your context already shows in its changed form.
- Your context already holds the review, the files as the fixer read and changed them, and the fix-check rubric, so never re-read what your context shows.
  Make at most 6 further tool calls, each for something your lens needs that your context lacks.
  End your report with one line per such call, saying what you read and why your context lacked it.
- You are read-only: never use a write or edit tool, never write, edit or delete a file outside a throwaway repository you created as below, on the target and every repository you did not create run only git commands that read, such as `git diff`, `git log` or `git show`, and spawn no fork or subagent of your own.
  To check how git behaves you may change state only in a throwaway repository you create under `.scratch/` at the literal path `.scratch/gitcheck-<lens>`, or `.scratch/gitcheck-<lens>-<n>` for a second one,
  with `git init`, or with `git clone` or `git worktree add` run from such a throwaway repository;
  a push from it may go only to another such repository, by its path or by a remote you pointed there,
  and after any `ln`, any `git remote` change run under `--git-dir` or `--work-tree` or after a bare `cd` or `cd -`,
  or any git config key starting `remote.`, `url.`, `branch.`, `include.` or `includeif.`,
  or any `$` or backquote the command does not resolve in a key given to `git config`, `-c`, `--config-env`
  or git clone `-c` or `--config`, or unquoted in a `git config` option or option value,
  in a word before git's subcommand or in a git clone setting, every push breaks this rule.
  In every git command name a throwaway repository by its literal path,
  or by a shell variable the same command set to it beforehand in a plain `NAME=value` segment,
  as in `d=.scratch/gitcheck-<lens>; git -C $d commit`;
  a variable set in another command, by a loop or read, or from `$(...)` cannot be resolved,
  nor can a value built from a variable the command never set, such as `$PWD` or `$$`,
  and a git write through it breaks this rule.
  Start that segment at the start of the command or after a `;` or a newline, and end it with `;`, a newline, `&&` or `||`,
  outside parentheses and backquotes, in no list that a `&` backgrounds,
  and ahead of any loop, `if`, `case`, `{` group, function, here-document or new `IFS` value.
  A later word of the command that is the variable's name alone or starts with `NAME=` forgets it,
  so pick a name no later word uses.
  Reach a throwaway repository only through `git -C`:
  a git write under `--git-dir` or `--work-tree` breaks this rule even when it names a throwaway repository,
  since under `--git-dir` alone git takes the directory it runs in as the working tree,
  and under `--work-tree` alone it finds the repository from that directory but works on the files of the named tree.
- Before you return, remove each throwaway repository you created with `rm -r` on its literal path, since an `rm` on a path built from a variable is refused,
  and name each one you created in your report.
- Return your findings only as your final message, each with a severity (`BLOCKING`, `MEDIUM` or `LOW`, as the rubric defines them), the changed text it concerns, a one-line summary and the evidence, and start it with the list your lens asks for, if it asks for one; return "no findings" when you have none.

A fork spawns nothing; only the fixer and the subagents it starts to make its fixes spawn.

