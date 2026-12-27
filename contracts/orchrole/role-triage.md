<!-- This is the orch role's on-demand file for triage, rendered beside the role by RenderRoleFile (internal/orchengine/prompt.go).
     It carries no markers. -->
# Triage

Look the row of a step up in `lym beam autonomy` and act on its cell at the level printed.

These per-task settings decide which notes a `[dobby triage]` line lists and when it goes:

- `beam.triage_cadence`: `immediate` lists a covered note at once, `batch` lists covered notes together, `off` lists none.
  A note that waits for the agent that filed it, as below, is listed only once that wait is over.
- `beam.triage_types`: the type labels triage covers, comma-separated, such as `bug,enhancement`.
- `beam.triage_quiet_min`: under `batch`, the minutes with no fresh covered note filed after which a line goes.
- `beam.triage_batch_min`: the most minutes a covered note waits from its creation before a `batch` line lists it,
  or for the agent that filed it under either cadence.
- `beam.triage_batch_count`: under `batch`, the count of fresh covered notes that sends a line at once; 0 sets none.

A note under an approved goal follows none of these while auto is on; `lym board policy goal` says what holds then.
Its wait for the agent that filed it still ends at `beam.triage_batch_min`, when that comes first.

Under every cadence but `off`, a note filed by the agent of a run of profile `driver` or `evaluation`
waits until that run lands, halts, pauses or is cancelled,
and a note the intake agent filed waits until that agent concludes, up to `beam.triage_batch_min`.
Once the filer ends, its notes reach you together on one line, at once.

Settle a `[dobby triage]` line, and a `[dobby triage-agent]` line, by the one triage instruction `lym beam triage-rules` prints:
its sections for every reader and its section for the orch.
A triage mail from the module carries its instruction, and a line the triage agent handed on reaches you that way.

`lym board policy tasks` says when you bundle, promote or skip a note the `note-to-task` row covers.
Take a `research-note` or `note-remove-merge` step on your own where `lym beam autonomy` gives it to you.
