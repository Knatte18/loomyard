<!-- This is burler's fix self-check part.
     It is the procedure by which a twill fixer has read-only forks check its own change set.
     The check runs before the fixer writes the fixer-report.
     `selfCheckBlock` (internal/burlerengine/prompt.go) fills it.
     `composeFixPrompt` injects the result as burler-step-fix's optional self_check marker value.
     It does so in a round whose profile names a fixer fan.
     It declares two required markers.
     {{.rubric_path}} is the deployed fix-check rubric's path;
     and {{.lens_list}} is the fixer fan's lenses as one bullet per lens in fan order.
     The fan-fragment-run fragment it includes adds three more:
     {{.fan_member}} is the word for one member of the fan;
     {{.lens_report_path}} is the path each fork's report is saved at;
     and {{.lens_report_spec_path}} is the deployed spec of that report's format. -->
## Self-check of your fix by forks (BLOCKING — after every fix, before the fixer-report)

Once every finding has its disposition and every change is made, and before you write the fixer-report, run this procedure once.
It checks the change set you just made, which no later step of this round reviews.

1. Read the fix-check rubric at `{{.rubric_path}}`, so every fork you spawn inherits it.
2. Spawn the lenses below in one message, one fork per lens, {{template "engine-fork-spawn"}}.
   Each fork's prompt is the fork boilerplate below plus its lens text and nothing else: no hint at what you think is wrong, no direction to read code.
3. Wait for every fork to return: {{template "engine-fork-wait"}}
   {{template "fan-fragment-run"}}
   These lens reports are part of your write surface, beside the fixer-report.
   These lens reports and this removal are the two exceptions to the "nothing else" of the write surface above.
   Then remove each throwaway repository and trial folder a fork's report names that is still on disk, with `rm -r` on its literal path.
   For each lens whose fork returned no report, list `.scratch` and remove each `trial-<that lens>`, `gitcheck-<that lens>` and `gitcheck-<that lens>-<n>` entry still on disk the same way, by its literal path.
4. Judge every fork finding: merge duplicates across lenses, then give each one of the three dispositions of the Fix-everything rule above, decided in that order.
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
- You are read-only: never use a write or edit tool, never write or edit a file outside a throwaway repository or trial folder you created as below, and delete none outside one but a file your own trial left, as below, on the target and every repository you did not create run only git commands that read, such as `git diff`, `git log` or `git show`, and spawn no fork or subagent of your own.
  To check how git behaves you may change state only in a throwaway repository you create under `.scratch/` at the literal path `.scratch/gitcheck-<lens>`, or `.scratch/gitcheck-<lens>-<n>` for a second one,
  with `git init`, or with `git clone` or `git worktree add` run from such a throwaway repository;
  never `git push`, not even between two such repositories, since a shell guard refuses it:
  run `git fetch` in the receiving repository instead.
  To try out the changed program, have it write every file, a redirect's output included,
  in a trial folder you create at the literal path `.scratch/trial-<lens>`, and try odd file names only there.
  A file your own trial left elsewhere in the worktree is the one other thing you may remove, before you return:
  with `rm` on its literal path, or, when `rm` is refused for its name, by its id through `lym loom set-aside`;
  name it in your report.
  The target's HEAD, branches, tags, stash, index and files are compared before and after the forks,
  and a change, one stray empty file included, fails the round.
- Before you return, remove each throwaway repository and trial folder you created with `rm -r` on its literal path, since an `rm` on a path built from a variable is refused,
  and name each one you created in your report.
- Return your findings only as your final message, each with a severity (`BLOCKING`, `MEDIUM` or `LOW`, as the rubric defines them), the changed text it concerns, a one-line summary and the evidence, and start it with the list your lens asks for, if it asks for one; return "no findings" when you have none.

A fork spawns nothing; only the fixer and the subagents it starts to make its fixes spawn.

