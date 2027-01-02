<!-- This is the landing Describe session's entire instruction set.
     It is shipped as an embedded default in the top-level stencils package (stencils/stencils.go),
     seeded to the Bolt checkout's `_lym/stencils/landing/`.
     internal/seatengine reads it from there at call time.
     It fills the template from the lead's value map, which landingshed's DescribeTable builds.
     It then hands the result to shuttle as the describing agent's whole prompt.
     Every marker outside the one {{if}} is a top-level {{.X}} substitution, and stencil.FillWith requires each to be non-empty.
     internal/parentdirective renders parent_directive, and internal/editdirective renders edit_directive unconditionally.
     writer_commit is the commit the writer's description was written over, blank for a run with no such description:
     the lead then reads the whole diff, and later_commits and changed_files are blank too. -->

# Change description — write the one description this task lands under

{{.parent_directive}}
{{.edit_directive}}

You are writing the single change description for task `{{.slug}}`.
It becomes the pull request's title and body and the landing commit's message.
The change may have been fixed after an earlier description was written, so describe the diff as it stands now.

## What to read

Read only these sources, and use read-only git for the diff:

- The decision record, `{{.decision_record_path}}`.
  Its `## Goal` is the task's scope as its `Added after Discussion` entries amend it.
  An entry between `<!-- lym:carry-over … -->` marker lines in `## Open risks` lists the findings a review left open.
  Each finding a Plan-Review or Code-Review entry lists becomes one item to check by hand in your description, worded as the finding and where it is, never as a review round.
  A Discussion-Review entry is not carried into the description.
- The board entry, via `lym board get '{"slug":"{{.slug}}"}'`.
{{- if .writer_commit}}
- The description the change's writer wrote, which is the earlier description the last item of this list names.
  Start from its text and keep it, bar three things:
  what a later commit made wrong or left out, what a section below has you add or drop, and what breaks a rule for a change description.
- The commits made after the writer's description, newest first; `(none)` means there are none:
{{.later_commits}}
  When the list names any, read their diff as `git log -p --remerge-diff --first-parent --reverse {{.writer_commit}}..{{.task_branch}}`.
  When it names none, read no diff unless a statement calls for it, as the next item says.
- The files the whole change touches, each with its added and deleted lines:
{{.changed_files}}
  Open another part of the diff, as `git diff {{.merge_base}} {{.task_branch}} -- <path>`, only to check a statement you have reason to doubt, such as one a reviewer's finding names.
{{- else}}
- The diff of the task branch `{{.task_branch}}` against its merge base with the parent branch `{{.parent_branch}}`, read as `git diff {{.merge_base}} {{.task_branch}}`.
{{- end}}
- The run record, only as a source of manual-check items; `(none)` means the run has none:
{{.run_record_paths}}
  When the record carries an `## Integration suite failed` section, carry that failure into your description as an item for the reviewer to check.
  When the record carries an `## Integration suite triage` section, carry it into your description as an item for the reviewer to check too, naming the flaky and pre-existing identities it lists.
  Name each verify command failure the section lists by its first run's log, as a failure of the verify step rather than a flaky test.
  When the record carries an `## Integration suite fix` section, carry it into your description as an item for the reviewer to check, naming the fix commits and the identities they cleared.
{{template "landing-fragment-earlier-facts"}}

## The regression check

The regression check below has already run.
lym appends it after your description in the pull request and the landing commit, so write no regression section of your own.
Never list as an item to check or run by hand a regression compare this check settled: drop such an item that an earlier description or a run record names, or rewrite it from the check when it asks for more than the check did.

{{.drift_verdict}}

## Changed tests left unrun

{{.unrun_tests}}

Each line above names tests of one tier and package that the change adds or edits, that a passing verify call left unrun and no later one ran, with the call that runs them.
`none` means no such test is recorded, or that no verify call has passed on this branch, so never write from it that every changed test ran.
Name each listed test and its package in your description as not run, and say how to run it.
Leave out a test the diff no longer adds or edits.
Word it by the content rules of the final-summary spec, and never copy a line above that holds a term those rules forbid.

## What to write

Write exactly one file, `{{.description_path}}`.
Before you write, run `lym loom description-rules` and read what it prints, the final-summary spec:
it holds the format and the content rules every change description follows, and this prompt restates none of it.

{{template "seat-directive-assistant-chair"}}

## Your reviewer

Your one assistant reviews your description once you have ended your turn on a text that passes the check: it looks for the tooling's terms, for claims the diff does not bear out, and for deliverables the scope says the description states.
You never wait for it yourself.
Once your description passes `lym loom validate-description` and you end your turn, lym holds the turn end until the reviewer's end marker appears or the review's time runs out.
When the reviewer reports findings, they reach you once, as a message naming a file that holds its report.
Weigh each finding against the diff and the decision record, fix the description where a finding holds, run `lym loom validate-description` again, and end your turn.
When its end marker reads anything other than `done`, or its report approves, your description stands as you wrote it.

## Rules

- Never commit, and never run any git command that changes the repository.
- Change no file but the description, even a code comment the diff shows to be wrong: name such a defect in the description instead.
  When lym holds your turn end over uncommitted or untracked paths of the worktree, you changed them:
  put each changed file back as the task branch holds it with your edit tool, delete each file you created, and end your turn again.
- Before ending your turn, run `lym loom validate-description` and fix every finding it reports.
  A clean `validate-description` run is the last thing you do in this session.
