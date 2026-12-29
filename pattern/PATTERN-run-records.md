# PATTERN-run-records

## Project record

Rule: Changing a beam project's scope once its pawl run passed Preflight:
only `lym loom decision add` or `replace` `<beam-slug>` on its project record, never a board body edit;
a member reads the record from the beam's worktree, never writes it.

Review alone holds it.

## Friction capture

Rule: Halting or crash-resuming a run:
Go writes a note via `internal/friction`;
no note handed on to the hub friction directory is deleted before a reflection covers it. (test)

A run hands no note on when `selfreport.agent_issues` is off or its own worktree's `loom.friction.model` is empty.
No reflection starts when the setting is off or the dobby worktree's model is empty,
and a note already handed on is then kept.

A copy of a run's notes is written only by `friction.CopyNotes`, so the notes keep their one writer.
A reflection that timed out covers no note.

## Run usage record

Rule: Recording an agent session's tokens and cost per session under a run's `_lym/usage`:
only shed's one usage writer, one file per session;
a cost report reads token counts and session costs only from those files, never from a review round's usage record.

Review alone holds it.

## Kept run records

Rule: A run's Code-Review findings, parent-review ask record and reports, landing fixer and fix review reports,
row gate fixer records, reports and replies, landing record and index row are tracked records under `_lym/`.

The copies live in the kept directory (`shedrun.KeptDir`), which the status commit stages
and whose `.tmp-*` names the records repository's exclude line keeps out.
Each has its one writer:
`internal/burlerengine`'s ask record update, `shedrun.KeepLandingReport`, `internal/gatefixer`'s row store,
`shedrun.WriteLandingRecord` and `shedrun.WriteIndexRow`.
The row gate fixer records live in their kept subdirectory from spawn on,
so a fixer's end, outcome and verdict reach the archive.
A review artifact added later, such as a Describe reviewer's findings, is kept in the run's tracked records too.
The records fork that fabric's `add` makes for a new pair leaves the parent's kept directory out,
so that pair's run starts with none of its parent's kept records.

Review alone holds it.
