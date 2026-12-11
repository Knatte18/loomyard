# PATTERN-run-records

This cluster guards a run's friction note, usage record and project record:
each has one writer, `internal/friction`, shed's usage writer or `lym loom decision add` or `replace`.

## Project record

Rule: Changing a beam project's scope once its pawl run passed Preflight:
only `lym loom decision add` or `replace` `<beam-slug>` on its project record, never a board body edit;
a member reads the record from the beam's worktree, never writes it.

Held by review alone; no test enforces it.

## Friction capture

Rule: Halting or crash-resuming a run, or refusing in webster:
Go writes a note via `internal/friction`; none is deleted before a reflection covers it. (test)

A copy of a run's notes is written only by `internal/friction`'s `CopyNotes`, so the notes keep their one writer.
That holds for the copies batten's Land row hands on to the hub friction directory,
and for the copies a dobby's reflection step makes from there into its attempt directory.
The step deletes a note in the hub friction directory only once the reflection that covered it wrote its report;
a reflection that timed out leaves every note for the next one.

## Run usage record

Rule: Recording an agent session's tokens and cost per session under a run's `_lym/usage`:
only shed's one usage writer, one file per session;
a cost report reads token counts and session costs only from those files, never from a review round's usage record.

Held by review alone; no test enforces it.

## Kept run records

Rule: A run's Code-Review findings, parent-review ask record and reports, landing fixer and fix review reports,
row gate fixer records, reports and replies, landing record and index row are tracked records under `_lym/`.
The copies live in the kept directory, `_lym/` + `lymdirs.KeptDirName`,
which the status commit stages and whose `.tmp-*` names the records repository's exclude line keeps out.
Each has its one writer:
`internal/burlerengine`'s ask record update, `shedrun.KeepLandingReport`, `internal/gatefixer`'s row store,
`shedrun.WriteLandingRecord` and `shedrun.WriteIndexRow`.
The row gate fixer records live in their kept subdirectory from spawn on, so a fixer's end, outcome and verdict reach the archive.
A review artifact added later, such as a Describe reviewer's findings, is kept in the run's tracked records too.

Held by review alone; no test enforces it.
