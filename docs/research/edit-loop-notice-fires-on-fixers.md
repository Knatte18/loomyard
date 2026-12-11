# Edit-loop notices on Code-Burler-Fix runs that went on

```yaml
date: 2026-12-11
commit: bbd12c572
by: edit-loop-notice-fires-on-fixers, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

## Question

Between 13:00 and 13:40 UTC on 2026-12-11 the edit-loop watch in `internal/shuttleengine/editloop.go` sent its notice for four runs:
`relaunch.go` in shuttle-run-record-stale-save, `mailbox.go` in autonomy-mailbox-head-blocks,
`replay.go` in running-project-body-uneditable and `targetdirs.go` in dag-batcher-run-stops.
Each named the `code-burler-fix` agent, and the first three went on to their next row without a loop.
What makes a fixer return a file to earlier content three times without looping?

## Sources

- Every edit-loop notice in the creel journals under the Bolt checkout's `.lym/creel/journal/`, 2026-12-04 to 2026-12-11, found by the notice's wording.
- The edit records files of the darn writers still on disk on 2026-12-11.
  The four runs' own run directories had been torn down, so their edit records were not read.
- The fix step stencil `contracts/stencils/burler/burler-step-fix.md` and the watch's code at the commit above.

## Findings

### Every notice came from the fix session, at exactly the count

The journals hold 18 edit-loop notices over the eight days.
All 18 name the `code-burler-fix` agent of a run, the session itself and never a subagent, and all 18 report exactly 3 repeats, the template's `shuttle.edit_loop_edits`.
No darn writer, Plan or Discussion session got one.

### The fix step's red-check rule makes three returns per three tests

The fix step's red-check rule has the fixer show that each test it adds or changes fails while the code it covers is broken:
break the code in the working tree, run the one test, then restore the code by editing it back to its intended text.
The restoring edit leaves the file with the content it held before the break.
The watch counted any edit whose content hash matched an earlier edit's in the window as a repeat,
so each red-check of a test covering one file counted once, and the third reached the count.
A writer runs no red-check, which is why no writer got a notice.

### A walk-back counts the same way

An agent that undoes a run of edits one by one, as after a failed verify, passes through each earlier content once.
Each step back matched an earlier edit's content, so undoing three edits of one file also reached the count.

### Lens fixers editing one file do not explain it

The watch keys its count by agent and file, so a fixer's subagents each count apart, and every notice named the session itself.
Edits batched in one message do not explain it either:
the writers' edit records show a distinct content hash for each edit of a batch, so the hook hashes each edit's own result.

## Conclusion

A return to the content right before a change is an undo, and neither a red-check's restore nor a walk-back is a loop.
A loop shows itself when the agent redoes content it had undone.
Counting only such redos keeps the notice for an agent that keeps undoing and redoing one change, once per redo,
and drops it for a restored break and for a walk-back.
Raising the count for fix rows alone would have hidden a real loop in a fixer for longer, and still fired on a fixer that red-checks more tests in one file.
