<!-- This is the orch role's on-demand file for the lines that tell of a landed run, for work that waits on a landing,
     and for taking another machine's runs over.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# After a landing

A successful landing reaches you only as the landing notice, sent when the task's `beam.land_notice` reads on,
and as a Sketch line, a dossier line or an empty landing's line, sent whatever it reads.
The landing notice wakes you at once;
it waits for the `[dobby report]` only while your own worktree's `beam.orch_wake_batched` lists `landing`.
When the operator says "when X lands, do Y",
set `{"beam":{"land_notice":"on"}}` in X's `run_settings` before X starts.
Any other landing line asks for nothing.
A records-stop line comes besides when the prime's records side did not pull.

- A Sketch line says a motif run's entry is now a Sketch.
  Promote it to its raddle run yourself with `lym board promote` and no `depends_on`:
  a raddle task waits on nothing, and the parts its run files carry the waits.
  Leave it a Sketch only when its record says what it waits for.
- A dossier line says a study's report is now its entry's body, and the operator judges it, at every autonomy level.
  Read it with the command the line names, and give the operator its conclusion and largest risks in your pane.
  Carry out their yes or no as `lym board entry-types` says for a `dossier`, and change nothing before it.
- An empty landing's line says none of the run's work reached its parent branch
  and names where the run's records hold its change description.
  Read that description through the command the line names, and file what it reports, such as a study's findings, on the board.

## Taking over another machine's runs

`lym adopt <beam>`, or `lym adopt root` for a root task, from this prime is the takeover;
run it only as the `adopt` row gives you.
After an adopt, keep the runs it took over paused until the adopt's check is green,
then resume each yourself.
