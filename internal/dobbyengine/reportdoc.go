// reportdoc.go holds the package documentation's sections on what the dobby tells the orch.
// They cover the batched report, the run watch, the gate-hold notice and the cut-off starts.
// They also cover the login keep and the engine version, farm thread and held lock watches.

// The batched report:
//
//   - The hand-backs, chases, run notices, landing notices and lym settles the dobby sends the orch carry an event class.
//     A halt it reads is a hand-back, a `[dobby chase]` line a chase, and a run notice a run-notice.
//     The line of a run that landed is a landing, bar a Sketch line, a dossier line and the line of an empty landing;
//     those lines and the line of a run that ended without landing are hand-backs.
//     A stop lym or one of its cold agents settled alone is a lym-settle, which its own site records.
//   - A hand-back, a chase and the gate-hold notice always wake the orch.
//     Any other event of a batchable class is batched, at every level, when the dobby's own `beam.orch_wake_batched`,
//     the worktree that flushes the event, lists its class; every other wakes the orch.
//     A triage settle whose drafts the module offers is the exception: it is recorded with no delivery
//     and listed in no report.
//   - A batched event is recorded in the hub's event record and no line goes;
//     every event records its class and the dobby's worktree as its beam,
//     and its delivery, batched or wake, where it has one.
//   - Every dobby runs the flush on its scheduling ticks, whatever its own level, at most once per `beam.report_batch_min`.
//     It sends nothing while no batched event of its scope is unreported,
//     so an event batched before the dobby's list changed still goes.
//   - The scope is the events of the runs whose nearest open parent beam on the board is the dobby's worktree,
//     the prime's for a run under no open beam;
//     an event with no slug, or whose slug the board no longer holds, is in scope when its beam names the worktree.
//     So is an event whose beam is a project the board holds as done.
//     Only that beam's own mark knows which of its events were mailed.
//   - A flush lists, in one mail through Report.Post, every batched event of its scope stamped from the mark's start
//     whose id the mark does not hold, one line each with its run, class, actor and why.
//     So a line another machine stamped earlier, which reaches the record by replay, is listed once.
//   - The mark at Geometry.ReportMarkPath is a never-tracked cache.
//     It holds the ids its mails listed that the record still holds, so the record's pruning bounds it.
//     It advances only once the mail went out, so a failed post is tried again on the next tick.
//     A fresh machine without it lists the events stamped from the dobby's start.
//   - A flush that sends a mail records a report-flush event.
//
// The run watch:
//
//   - Each scheduling tick reads every listed run:
//     its derived state, batten's state, row, reason and history, and the child's state, row, reason and history.
//     The child is read only when a status file was written since its last read.
//     A child that does not read or has no status keeps the child part read last.
//     A child written after the runs were listed owes nothing: the run keeps its memory, and the next tick reads it.
//   - A run's `beam.run_watch`, read through Deps.RunWatch.Level, is stops, rows or off.
//     Stops owes a line for a change to a stop, rows for every change, off for none.
//     A run whose level never read keeps no reading, so its first read tells the standing stop.
//   - The level kept is the one read ahead of the Land row:
//     the task worktree that sets it is torn down before batten reads done, so a later read would answer a parent's.
//   - A stop is a derived state of paused, cancelling or cancelled,
//     a batten state other than running, or a child state other than running or done.
//     A derived state of halted is no stop of its own only while the child part is current:
//     read this tick, or unchanged since the last read of a child status that is there.
//     A finished child is no stop, so a normal landing tells no stop,
//     while a failed Land or Worktree-Teardown row stops batten and tells its own.
//     A stop is new when the derived, batten's or child's state, the child's being read, the episode or AskedPause changed.
//     The episode is a history length plus its newest entry's folded repeats, so a repeated block at one row counts.
//   - A halted child's stop that Deps.RunWatch.ArbiterHolds reads as held by its arbiter keeps no reading and owes no line.
//     A resume by the arbiter then leaves no stop to tell, and its hand-on or a passed deadline tells the stop.
//     A hold that does not read holds nothing.
//     A derived state of halted counts as the child's halt, so a stop whose child does not read is held too.
//     Only a stop the child's halt alone makes is asked about:
//     one that batten's state, a paused, cancelling or cancelled run or a died wait also makes is told.
//     But once after a held reading, a paused run with no died wait keeps no reading and owes no line until the next one.
//   - A run listed Waiting, whose live driver waits out a network failure, keeps its last reading and owes no line.
//   - So does a batten stop while batten's driver lock is held and no pause or cancel covers the run:
//     the live driver re-steps or judges it, and lets go of the run only once it hands the stop back.
//     A stop it settled is never told, and one it handed back is told once the lock is free.
//   - A run listed WaitDied, whose driver died while it waited, reads as one stop,
//     and its line names the producer and failure class the wait record holds.
//   - A landed run owes no line at any level, since `beam.land_notice` is the one setting for landing mail.
//   - A run held only by pauses a trial or the receiving orch asked for owes no line: its line stands in the dobby log alone,
//     and the paused child's halt is never chased. A halt under such a pause, and any other pause, is told.
//   - The memory is State.Watches, keyed by slug, which outlives the run's entry in the pass records.
//     It is dropped once the run is no longer listed, owes nothing and has no batten status.
//   - An owed line stays in the memory until Deps.RunWatch.Post posts it, oldest first.
//     A post that finds no orch counts no attempt.
//     A failing post is retried a probe interval later and dropped after three failures,
//     and a line owed an hour of awake time is dropped.
//     A run's newest line dropped, whether for age or after its failed posts, restores the reading before it,
//     so a stop that still stands is owed again on the next tick.
//   - A nil Level or Post watches nothing.
//
// The gate-hold notice:
//
//   - On each probe tick that schedules, dobby reads the held gate slots through Deps.GateHolds.
//     The slots one process holds are one hold, which starts at the earliest of them.
//     A hold belongs to the listed run whose task worktree it works in.
//   - The bound is `beam.gate_hold_factor` times the largest `gate.tiers.<tier>.timeout_min` of the hold,
//     or `beam.gate_hold_min` minutes when it has none; a factor of 0 sends nothing.
//   - The bound runs on awake time, so a machine sleep delays the notice.
//   - A hold past its bound gets one `[dobby notice]` line, whatever the run's watch level.
//     It names the slots, tier, site, start, bound, the holder's process tree with each process's CPU time,
//     and the processes outside the tree that carry the holder's environment marker.
//     Each list names the busiest processes and counts the rest.
//     A tree or marker scan that fails still sends the notice, naming the tree as unreadable.
//   - The noticed holds are kept in State.Watches, so a re-exec sends no second line, and a failed post is retried.
//     A new hold, by another process or with another start, is noticed again.
//   - A line that went out is recorded as a run-notice event; it always wakes the orch and is never batched.
//   - The stall chase runs earlier in the tick, so a hold whose gate stall's chase was sent gets no notice.
//     While a pause holds that chase or its send fails, the notice goes.
//   - The step only reads: it ends no process and frees no slot.
//
// The login keep: only the dobby wired with Deps.Logins.Accounts, the prime's, runs it.
// It tells the orch once of each account whose login runs out soon or ran out.
//
// The engine version watch: only the dobby wired with Deps.EngineVersions, the prime's, runs it.
// It tells the orch once when the hub's sessions move onto another version of an engine's program.
//
// The farm thread watch: the prime's dobby tells the operator once of each change in the threads farm gate records name.
// The line goes to Slack while the operator is away and Slack reaches them, else to the orch through Deps.Notice.
//
// The held lock watch: the prime's dobby tells the orch once of each lock below Deps.LockDir held for 10 awake minutes.
// It leaves out a lock its holder marked as lasting, ends no holder, and tells nothing while the dobby's loop blocks.
//
// The cut-off starts: a scheduling probe tick posts a line on each agent whose start was cut off, then ends its session.
// It looks in the dobby's own worktree and in that of each root-driven beam Deps.DrivenBeams lists.
package dobbyengine
