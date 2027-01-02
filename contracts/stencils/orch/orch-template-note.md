<!-- This is the template for the handoff.
     RenderNoteTemplateFile (internal/orchengine/prompt.go) renders it to a file.
     The session fills it in at the path the handoff request names and ends its turn.
     It carries no markers. -->
# Handoff

Runs, the board and anything else `lym` can read stay out of this handoff: the next session reads them from `lym`.
What the operator has already been told stays out when it needs no further step.
The path of an output file stays out too: whoever writes the file gets it from `lym loom output-paths`, run in the run's worktree right before writing.

## Doing now

What you are doing right now, including any fork or edit left half done, and the slug of each run whose stop an open fork investigates.

## Next step with the operator

What is agreed with the operator as the next step, if anything.

## Waiting on the operator

Questions waiting on the operator.
