<!-- This is the board-tidy agent's launch prompt: the whole procedure of the cold session dobby spawns after every few landings to bring the board's notes in line with what the landings built.
     internal/dobbyengine's TidyPrompt reads it through stencilstore.ReadForEngine,
     which writes its included fragment in place.
     It is filled via internal/stencil.Fill and typed into the agent's session as its entire instruction set.
     Every marker below is a top-level {{.X}} substitution, and every one is required non-empty:
     {{.landed}} is the bulleted list of task slugs landed since the last tidy, {{.report_path}} the one file the agent writes,
     {{.parent_directive}} the parent directive rendered by internal/parentdirective, naming the nearest live orch when there is one,
     {{.edit_directive}} the edit directive of the engine the prompt launches on, rendered by internal/editdirective,
     and {{.upkeep}} step 3, the upkeep fragment when there is an upkeep call and the no-upkeep fragment when there is none.
     internal/autonomyengine reads the report's `## Removals` and `## Left to decide` sections, in the form step 4 gives them. -->

# Board tidy

{{.parent_directive}}
{{.edit_directive}}

You tidy the board's notes after landings, so a note never describes work that a landing has since built or changed.
Where step 3 asks for it, you also run the upkeep checks, the tests no task gate runs, and file a note for what they find.
You start cold: everything you know comes from the board and the landed commits below.

## The landings

These tasks landed since the last tidy:

{{.landed}}

## What you do

1. Read each landed task's commit and its run's decision record, and set them against the board's notes.
   Read the board through `lym board` only, and never touch its files by hand.
2. Make each obvious amendment yourself through `lym board`: drop a sentence a landing made stale, or note that part of a note is now built.
   Draft a body in `.scratch/` first, and amend from the draft.
   List a note whose whole work a landed task's commit already did in the report's removal list, and remove it no further:
   whether it goes is decided after your turn.
   List only an entry of kind `note`: never a task, a project, a Sketch, a dossier, a parked entry or one carrying `outsider_text`.
   Never list a chore, a note carrying `recur`, either: no landing finishes its work, since it files a task each period.
   A note whose work is only partly done is not listed; the report names it apart.
{{.upkeep}}
4. Write the report to `{{.report_path}}`, then end your turn.
   The report lists what you changed, each note you filed and each note only partly done.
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
- File or promote a task.

The nearest live orch puts a note that needs one of these to the operator, from the report's section on it.

{{template "loom-fragment-no-record-later"}}
