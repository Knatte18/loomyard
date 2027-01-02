// upkeepdoc.go holds the package documentation's sections on the recurring upkeep.
// They cover the board tidy, the friction reflection, the old agent reports and the build cache trim.
// They also cover the camp keep, the board squash and the archive tag expiry.

// The board tidy:
//
//   - Each tick records every Land Done that names this machine as counted in the state record,
//     so a restart counts none twice and a record read for the first time counts every earlier landing as seen.
//     While a tidy agent is in flight nothing is counted.
//   - At every `beam.board_tidy_every` landings, 0 meaning never, dobby spawns the board-tidy agent unless one is in flight.
//     It also spawns it when places stand free, no released task is ready to start
//     and Deps.TidyWaits lists a wait no agent was given as it stands.
//     The agent's one output is the report `.lym/beam/tidy/<UTC timestamp>.md`, which dobby posts to the nearest live orch.
//     Past `beam.board_tidy_timeout_min` dobby ends the agent and posts a no-report line.
//     The time the agent waited at usage limits counts toward neither that bound nor the describer's.
//   - A tidy step that fails is logged once per episode and holds no other step of the tick.
//     A report or no-report line that does not go out, as while no orch is live, is posted again on the next tick.
//   - The agent judges the waits Deps.TidyWaits lists, and drops each one neither task needs.
//     A wait an agent reported on is listed again only once one of the two tasks changes.
//   - The agent removes no note: its report lists each note a landed commit did whole, by its revised time and the commit.
//     While the autonomy module runs, dobby hands it the report with every open note's reading, in place of the post.
//     The module removes each listed note the tidy-remove-note row gives it after reading it again.
//     It mails the orch the rest, and a no-report line goes to the module the same way.
//   - A report with nothing in it for the orch or the operator is sent to no one and stands in the dobby log alone.
//   - On the prime's dobby, whose worktree is on the main branch, the agent also runs the upkeep checks before its report.
//     Deps.UpkeepCall renders their gate call, and the agent files a board note for each failure they report.
//     With no landing, no call or one that does not render, which is logged, the agent runs no upkeep checks.
//   - A landing whose run records `lym batten cleanup --apply` removed before dobby read them is not counted.
//
// The friction reflection:
//
//   - Every dobby of the machine shares the hub friction directory, which holds the notes each run's Land hands on,
//     one directory per run slug.
//     Each tick a dobby takes the directory's lock without waiting, and skips the step for the tick when it does not get it.
//     It releases the lock before it starts an agent.
//   - A covered-notes record beside the runs directory names the reflection in flight:
//     the worktree whose dobby started it, the notes it covers, its attempt directory, report, deadline and strand.
//     The record keeps at most one reflection in flight per hub and machine.
//     A record or retry state that does not decode reads as absent with a Warn, and the next write replaces it.
//   - With none in flight, once `selfreport.agent_issues` is not off and the dobby worktree's `loom.friction.model` is set,
//     the retry state's next start has passed and at least `loom.friction.reflect_every` run directories hold notes,
//     and the window is at least a minute: `loom.friction.timeout_min`, or the shuttle run timeout when that is 0,
//     the dobby copies the notes into a fresh attempt directory under its own `.lym/beam/friction-reflect/`,
//     keeping their `runs/<slug>/` layout, writes the record and starts one agent over the copies.
//     A record update after the start that fails stops the agent again.
//   - The starter's own dobby settles the reflection, whatever those settings read.
//     On the report it stops the agent, deletes the covered notes, the run directories left with no note
//     and its older attempt directories, clears the record and resets the retry state.
//     Past the deadline, which the agent's waits at a usage limit move later, it stops the agent, clears the record
//     and keeps every note; the next start then waits that window, at least a minute,
//     doubled per further failure up to a day.
//     It counts the failure first, and settings that do not load make the wait a day.
//     A record with no strand settles the same way.
//   - Any other dobby leaves the record alone while the starter's worktree stands,
//     and clears it, keeping every note and stopping no agent, once that worktree is gone or the deadline passed a day ago.
//   - The step writes only dobby log lines and posts nothing to the orch.
//     A step that fails is logged once per episode and holds no other step of the tick.
//
// The old agent reports: at its first scheduling tick and then once a day, the dobby removes old helper agent reports.
// They are those of the board tidy, the piecers, the triage agent and the intake agent, once reportRetention old.
// A report the state, triage or intake record names stays, and a folder whose record cannot be read is left alone.
// A state record that does not decode counts as naming no report.
//
// The build cache trim:
//
//   - Only the dobby wired with Deps.TrimBuildCache, the prime's, runs it.
//     It runs after the landing count on every tick whatever hold stands, and a tick an earlier step failed skips it.
//   - A trim is due when none has started yet, a day after the last one started,
//     and six hours after it once a landing on this machine has appeared since, into any beam or the prime.
//     Deps.MachineLandings reads those landings, apart from the landing count's own.
//   - State.CacheTrim keeps the last start and the landing mark, so a restarted dobby trims no sooner than due.
//     The start is recorded before the trim runs, so a failed trim waits for the next due time.
//   - The trim runs in the background, one at a time, and its outcome is one dobby log line at a later tick.
//     The binary check waits for a trim in flight, as it does for a teardown, so a re-exec never cuts one short.
//
// The camp keep:
//
//   - Only the dobby wired with Deps.KeepCamp, the prime's, runs it, on every tick whatever hold stands.
//   - A look starts the hub's tent camp when a tent switch is on and the camp is down or has to be renewed.
//     It fails too when the hub's policy lets no tent start, though the camp runs.
//     It runs in the background, one at a time, and the re-exec waits for it, so it never cuts a camp's start short.
//   - The next look is due campCheckEvery after the outcome of one that succeeded is read.
//     A failed one doubles the last wait, to at least campCheckEvery and at most campRetryCeiling.
//
// The board squash:
//
//   - Only the dobby wired with Deps.BoltSquash.Squash, the prime's, runs it.
//     It runs right after the build cache trim on every tick whatever hold stands.
//     Deps.BoltSquash.Squash is the verb below, which judges and acts.
//   - An attempt is due when none has run yet, on the first tick of a new UTC day,
//     and an hour after the last one started on the same day.
//     One that pushed a squash or found nothing to fold ends the day, and any other outcome is tried again at most hourly.
//   - A due attempt starts only with the hub's squash switch on, which Deps.BoltSquash.Enabled reads,
//     the root not read as owned by another machine through Deps.Owner, and no hub pause, read once at the start.
//     With the switch off, nothing rewrites the board branch.
//     A hub with no prime owner lets every machine's dobby try.
//   - State.BoltSquash keeps the last start, the day that ended, and the last outcome with its day.
//     The start is recorded before the verb runs.
//   - The verb runs in the background, one attempt at a time, and its outcome is finished at a later tick.
//     The binary check waits for an attempt in flight, as it does for a trim, so a re-exec never cuts one short.
//   - A finished attempt writes one dobby log line naming its outcome.
//     It records one event when its outcome differs from the last attempt's or that one started on another UTC day,
//     so a stuck retry records its repeated outcome once a day and a day's first attempt always records.
//     The event names the outcome, each fold with its commit count, the old and new tips and the error's text.
//
// The archive tag expiry: its rules are told in `archivetagexpiry.go`.
package dobbyengine
