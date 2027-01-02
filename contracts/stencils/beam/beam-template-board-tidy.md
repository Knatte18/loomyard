<!-- This is the board-tidy agent's launch prompt: the whole procedure of the cold session dobby spawns after every few landings, or when places stand free, to bring the board's notes in line with what the landings built and drop needless waits between tasks.
     internal/dobbyengine's TidyPrompt reads it through stencilstore.ReadForEngine,
     which writes its included fragment in place.
     It is filled via internal/stencil.Fill and typed into the agent's session as its entire instruction set.
     Every marker below is a top-level {{.X}} substitution, and every one is required non-empty:
     {{.landed}} is the bulleted list of task slugs landed since the last tidy, {{.waits}} that of the waits to judge,
     each the one item none when it is empty, {{.report_path}} the one file the agent writes,
     {{.parent_directive}} the parent directive rendered by internal/parentdirective, naming the nearest live orch when there is one,
     {{.edit_directive}} the edit directive of the engine the prompt launches on, rendered by internal/editdirective,
     and {{.upkeep}} step 3, the upkeep fragment when there is an upkeep call and the no-upkeep fragment when there is none.
     internal/autonomyengine reads the report's `## Removals` and `## Left to decide` sections, in the form step 5 gives them. -->

# Board tidy

{{.parent_directive}}
{{.edit_directive}}

You tidy the board's notes after landings, so a note never describes work that a landing has since built or changed.
Where step 3 asks for it, you also run the upkeep checks, the tests no task gate runs, and file a note for what they find.
You also drop each wait between two tasks that neither of them needs, so no task stands idle behind another for nothing.
You start cold: everything you know comes from the board and the landed commits below.

## The landings

These tasks landed since the last tidy:

{{.landed}}

## The waits

Each of these waits stands between two open tasks that name no file in common, and no tidy has judged it as the tasks now stand.
One marked as resting on a directory alone joins two tasks whose paths meet only at a directory one of them lists,
so nothing shows that they change the same file:

{{.waits}}

## What you do

Where the landings hold the one item `- none`, skip steps 1 and 2.

1. Read each landed task's commit and its run's decision record, and set them against the board's notes.
   Read the board through `lym board` only, and never touch its files by hand.
2. Make each obvious amendment yourself through `lym board`: drop a sentence a landing made stale, or note that part of a note is now built.
   Draft a body in `.scratch/` first, and amend from the draft.
   List a note whose whole work a landed task's commit already did in the report's removal list, and remove it no further:
   whether it goes is decided after your turn.
   List only an entry of kind `note`: never a task, a project, a Sketch, a dossier, a parked entry or one carrying `outsider_text`.
   Never list a chore, a note carrying `recur`, either: no landing finishes its work, since it acts again each time it is due.
   A note whose work is only partly done is not listed; the report names it apart.
{{.upkeep}}
4. Judge each wait listed above, and skip this step where the list holds the one item `- none`.
   Read both tasks whole with `lym board get`, and each entry or proposal their bodies name for what one needs of the other.
   - Drop the wait when neither task needs the other's result.
   - Keep it when one task builds on what the other makes: code, a verb, a file, a rule, a decision or a finding.
   - Keep it when you cannot tell why it was set.

   A shared directory is no reason by itself to keep a wait:
   a wrong drop there costs a merge conflict at landing, which a run resolves.

   To drop one, read the waiting task's `depends_on` with `lym board get` right before the write.
   Pass that list without the one slug to `lym board set-deps`, with your reason in `why`.
   A drop the board refuses stays a wait: leave it, and name it with the refusal in the report.
5. Write the report to `{{.report_path}}`, then end your turn.
   The report lists what you changed, each note you filed and each note only partly done.
   It holds a section headed exactly `## Dropped waits`, with one list item per wait step 4 dropped,
   naming the two tasks and why neither needs the other, or the one item `- none`.
   A wait you kept is no matter to decide.
   It holds a section headed exactly `## Left to decide`, with one list item per matter the orch or the operator must decide, with why:
   each note a landing superseded whole or changed in scope or design that you left standing,
   and each note that needs one of the acts under What you never do, but for the removals step 2 lists.
   With no such matter, the section holds the one item `- none`, and the report then reaches no one unless a removal is left:
   leave no matter outside the section.
   It also holds a section headed exactly `## Removals`, with one list item per note step 2 lists, in this form:

   ```
   - `<slug>` revised `<revised>` commit `<commit>`
   ```

   `<revised>` is the note's `revised` time exactly as `lym board get <slug>` printed it when you read it,
   and `<commit>` the landed commit that did its work.
   With no note to list, the section holds the one item `- none`.

## What you never do

- Remove any entry.
- Change a task's scope.
- Add a wait to a task, or drop one step 4 does not list.
- File or promote a task.

The nearest live orch puts a note that needs one of these to the operator, from the report's section on it.

{{template "loom-fragment-no-record-later"}}
