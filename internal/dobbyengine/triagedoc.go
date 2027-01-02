// triagedoc.go holds the package documentation's sections on new issues and notes:
// the intake, the triage, the triage agent and the sweep line.

// The intake:
//
//   - Only the dobby wired with Deps.Intake, the prime's, runs it, on its owner machine and only while no adopt hold stands.
//   - At every level it concludes the intake agent its record names once the report ends with `done`,
//     its strand has ended or its deadline has passed, whoever started it.
//     It sends one `[dobby intake]` line naming the notes filed, the entries folded into,
//     the issues closed, the issues that wait for the operator's vetting by count and first numbers, and each failed line.
//     It then clears the record, stops the strand and retries a line not sent on the next tick.
//     While the autonomy module runs, the module is handed the line with the failed and waiting issues, and remembers them;
//     otherwise the line goes to the nearest live orch through Intake.Post.
//     A report without `done` counts as none, and the line names the agent's start time and `lym board intake start`.
//   - The autonomy module's timer starts the agent, and the dobby has no timed intake step of its own.
//     The dobby gives that timer `beam.intake_interval_min` only on a probe tick of the prime's dobby that schedules.
//   - A conclusion owes the triage a line at every level, and so does a timed listing that started no agent.
//
// The triage:
//
//   - Every dobby runs it, through Deps.Triage, once at the end of each tick and only while no adopt hold stands.
//     It first tells the orch, once, of each setup step of an approved goal that waits on no open entry.
//     Triage.Notes reads every open board note but a recurring one, with its board chain's reading.
//     Triage.Level reads the dobby's own `beam.autonomy`, and Triage.Post sends a line to its own worktree's orch alone.
//     A post fails while that orch is not live, so the notes the line lists stay fresh for a later tick.
//   - A covered note is an open note under the dobby's own beam whose chain read, no Sketch, dossier, user or setup step,
//     not marked `outsider_text`, parked or waiting for a goal, that holds a type label its `beam.triage_types` names
//     and whose `beam.triage_cadence` is not `off`.
//     Where the settlement table's note-to-task row, under the note's cell overrides, gives the autonomy module the note,
//     these rules change.
//     The type labels also include bug and enhancement; under an approved goal every type counts, whatever the cadence.
//     A note whose `triage_skip` holds a reason is not covered,
//     nor is a feature note while the feature-note row answers operator for it, as it does under no approved goal,
//     nor, under no approved goal, a research note while the research-note row, under its cell overrides, answers orch,
//     nor a note titled `Decision for <slug>:`.
//   - State.Triage keeps the seen and held sets, the first triage's stamp, and every tick's start, end, level,
//     covered and read notes: the open non-recurring notes under the beam whose chain read, bar any waiting for a goal.
//     A note whose chain did not read at a tick is recorded as the last recorded tick recorded it,
//     is not listed at that tick, and changes no set.
//     A record written before the first-triage key counts as no triage yet, and its first tick holds every covered note.
//   - The held set takes a covered note outside the seen set at the first triage, every one;
//     when the tick starts past the gap bound after the last recorded tick ended, every one filed since;
//     and every one the last recorded tick read and did not cover, such as a note filed while its cadence stood at `off`.
//     The gap bound is twice the longer of idleCeiling and the probe interval;
//     a held note is never listed and never comes due, and no note the module takes under an approved goal is held.
//     A note the last recorded tick did not read at all, such as one a fetch brought in, is fresh.
//     A note that can wait for its goal leaves every set, so it is fresh once marked as needed or its approval ends.
//   - Under every cadence but `off`, a driver run's or the intake agent's note waits while that agent is in flight,
//     until the run lands, halts, pauses or is cancelled, the intake agent concludes or `beam.triage_batch_min` passes:
//     no line lists it, a sweep line included, and it is no fresh note, so one agent's burst of notes goes together.
//     The prime's dobby alone holds the intake agent's: those created since its start naming an issue of its listing.
//   - A fresh note is a covered note outside the held set that no posted line has listed.
//     A tick sends lines when a fresh note's cadence is `immediate`,
//     when the module takes a fresh note under an approved goal and nothing runs or goalNoteWait has passed,
//     when every fresh `batch` note has waited `beam.triage_quiet_min` since its creation, so none was filed within it,
//     when a fresh `batch` note has waited `beam.triage_batch_min` since its creation,
//     when the fresh notes number at least the smallest nonzero `beam.triage_batch_count` among the `batch` ones,
//     when a driver run's agent filed a fresh note, so that run's notes go at once once it ends,
//     or when an intake conclusion owes a line and a fresh note stands.
//     On a probe tick it also sends them once a listed note has waited `beam.triage_wait_h` and no line listed it due.
//   - A tick that sends lines sends one per triage group among the fresh and due notes, each stamped with its level:
//     the notes of one level that the note-to-task row, under each note's cell overrides, gives the module, or the rest.
//     A line lists its group's covered notes outside the held set by handle, slug, labels, age and new or due mark.
//     A line of notes the module takes asks the orch for tasks, and any other line for proposals to the operator.
//   - While the autonomy module runs, the dobby hands it each line through Deps.Module, as the triage agent says below.
//     While it does not, every line goes through Triage.Post, and a line of notes it would take asks for proposals.
//   - Where the release-draft row also gives the orch the release, under each listed note's cell overrides,
//     the line asks for each task's release in the step that makes it, so no draft offer delays it.
//     A line of two or more notes asks so only where the row also gives the release
//     at NoteView.BundledFixesReading, since a bundle may move to that project.
//     Each note's item then ends with its waits: NoteView.ModuleWaits, and the task made from each overlapping note
//     of the line that goes ahead of it, bug notes first and then the older ones.
//     It also names NoteView.YieldingTasks, the enhancements that are to wait on a bug note's task.
//     Otherwise the line asks for draft tasks alone, since each comes back as the autonomy module's draft offer.
//     A sweep line, or a line the triage agent hands on, asks the same way.
//   - A note enters the seen set, or is recorded as listed due, only once its line goes, and a line not sent is retried.
//     The owed flag clears at a tick with no fresh note, and otherwise once every line holding a fresh note has gone.
//
// The triage agent:
//
//   - The autonomy module starts it with `lym board triage start` over a handed line's notes, marks and level,
//     while Triage.Agent is wired; the line is recorded as a triage event as a posted line is.
//   - The verb starts the agent and writes the triage record the dobby concludes it from.
//     While a record stands, a line the agent would take is not handed, and its notes stay fresh.
//     So do the notes of a line the module drops, over a live agent or a start that left out every note, or does not send.
//     The module mails the orch any other line, and a note a start leaves out is recorded as listed.
//   - The agent runs from the stencil `beam-template-triage-agent` on the model beam.triage_agent names.
//     Its grouping follows `lym beam triage-rules`, and each task's recipe and profile `lym board entry-types`.
//   - At the end of every tick, whatever hold stands, the dobby concludes the agent once its report reads,
//     or once its deadline, moved out by its waits at a usage limit, has passed.
//     An agent it ends because its line never started has its record removed with its notes unmarked, so the line goes again.
//     It marks the triage record ended before it stops the strand, so the board refuses the strand's writes from then on.
//   - A settled report records one lym-settle event of the agent's strand, naming each task made and each note's outcome.
//     It is batched while beam.orch_wake_batched lists lym-settle, and otherwise sent as a `[dobby triage-agent]` line.
//     No report lists one that only made drafts where the module, told of them at the settle,
//     answers that it offers every one of them.
//     That line and a hand-on go to the autonomy module while it runs, and to the orch through Triage.Post while it does not.
//   - Where the release-draft row gives the release for the listing, as a line to the orch would ask it,
//     the prompt opens the release write and words each note's waits, and the triage record opens that write to the board.
//     The agent then sets each task's depends_on and releases it, bar a feature task under no approved goal.
//     Its settle names the tasks the board reads as released and asks the orch nothing;
//     a hand-on asks the orch to release the agent's tasks still drafts.
//   - An escalate, a report that does not read and the deadline owe the orch the line, which the triage record keeps.
//     It is rendered over the listed notes still covered, with the tasks the agent made, the notes it removed and its reason.
//     It is posted on every tick until it posts, and the record then marks it mailed, so no retry mails it twice.
//   - The notes the line marked new enter the seen set and leave the held set, and the due ones the due-listed set,
//     once the agent settles or its hand-on is mailed; the triage record then goes, so the next line starts an agent.
//   - A record that does not decode, or names no deadline or attempt directory, is removed with no mail.
//
// The sweep line:
//
//   - After the triage step, while the autonomy module runs and no triage record stands, the dobby hands it a sweep line,
//     over the notes triage did not take that the note-to-task row gives the module, at the first level that holds any.
//     Such a note is one triage does not cover, or a covered note still a note past `beam.triage_wait_h`.
//   - A sweep line skips a note whose chain did not read, a Sketch, a dossier, a parked note and an `outsider_text` one.
//     It skips a note that waits for the agent that filed it, one triage does not cover included.
//     It also skips a note whose `triage_skip` holds a reason, a feature note the feature-note row keeps for the operator,
//     a research note the research-note row gives the orch,
//     a note titled `Decision for <slug>:`, and a note a sweep line listed less than `beam.triage_wait_h` ago.
//   - Its notes are each marked due, and the agent concludes as on a triage line.
//     Once it settles or its hand-on posts, State.Triage.SweptAt takes its notes.
//   - A sweep line the module mails the orch, as on a refused start, puts its notes in State.Triage.SweptAt,
//     so it does not go again before `beam.triage_wait_h` has passed; so do the notes a start leaves out.
//     A line dropped over a live agent, or not sent, records nothing.
package dobbyengine
