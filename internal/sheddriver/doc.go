// Package sheddriver is the shed layer's Go driver and its tackler.
// It steps a run to each stop and decides the stop by a closed rule table.
// It asks a cold tackler agent about a stop no rule settles.
// The tackler's own deadline counts neither the time a pause covered its run nor the time the run waited at usage limits:
// before every check against it, the deadline moves out by both.
// It hands back to the run's parent everything it cannot settle.
// Tapestry, darn and sampler mount it through `lym loom drive`.
// Batten's `lym batten run` runs it in-process over its own run.
//
// # Told geometry
//
// The package is a told-geometry engine: it is handed every path it works on,
// and it reaches recipe behaviour only through `Deps` and `TacklerDeps`.
// PATTERN-shed-driver holds the rule, and `seam_enforcement_test.go` enforces the import bound.
//
// # The loop
//
// `Run` steps the run through `Deps.Step` and `Deps.Goto` and decides each stop's envelope.
// Before it acts on a stop it re-reads the status.
// A run another process is running, or whose run lock is held, ends the driver.
// A step that yielded ends the driver with `ExitYield`, nothing decided and the run left as it was.
// A pause covering the run holds the driver before it spawns or re-steps anything.
// Only a failed hand-back or a cancelled context is returned as an error.
// A context that ends while a step runs ends the driver with no stop decided, so a cancel of the run hands nothing back.
// `DriveVerb` holds the run's driver lock for the driver's life, a panic included, and refuses a second driver at once.
// That refusal exits with the code the recipe names for it.
//
// # The rule table
//
// The first row that matches a stop decides it:
//
//   - a finished run: done;
//   - a step that reported another holder of the run: exit and leave the run to the holder;
//   - an ownership error, or an error with no kind: hand back;
//   - a paused run: hold, and hand back;
//   - a stop the loop's envelope marks `resume_stop`, a loop lym ended for the run's next driver:
//     re-step, however often, and count that re-step toward no re-step cap;
//   - a stop the loop's envelope marks `deliberate_stop`, a loop lym ended on purpose: hand back;
//   - a landing halt whose status records a kind the told `Deps.TransientLandingHalt` check marks transient,
//     where the row's visit holds no re-run yet,
//     and the settlement table gives the landing class at the row's halt count to no operator: re-run it once;
//   - a blocked stop the loop's envelope marks `hand_back`, or the told `Deps.HandsBack` check marks: hand back;
//   - a blocked stop whose reason starts with the bounce-budget-exhausted prefix:
//     re-step within the settlement table's bound, which grants one more budget, and hand back past it;
//   - a blocked stop whose reason starts with the precondition-unmet prefix: hand back;
//   - an awaiting stop the arbiter would admit: the arbiter decides;
//   - an awaiting stop with a parent notice: relay the notice and hand back;
//   - any other awaiting stop: hand back;
//   - a start refused for want of an approval only the operator gives, as the stop's refusal kind says:
//     hand back under the operator-step class;
//   - a stop the on-disk build could change, after the last step ran another build:
//     hand over to a fresh driver of the on-disk build, once per build;
//   - a refused board claim, when `Deps.BoardSync` is wired:
//     sync the board and re-step within the table's bound, and hand back past it;
//   - an agent that never became ready, a lost strand or a timed-out session:
//     start the row's producer afresh within the table's bound, and hand back past it;
//   - a Stuck after the row's gate attempts ran out on an entry only the run's parent settles:
//     hand back, so the run stays blocked at the halt the parent's settling verb is admitted at;
//   - a Stuck after the row's gate attempts ran out: re-step in a fresh producer session within the table's bound,
//     and hand back past it;
//   - a stop an applied tackler resume returned to: the arbiter decides;
//   - a blocked stop the told `ArbiterSeam.JudgesFirst` marks: the arbiter decides, with no tackler call;
//   - a git transport or GitHub API failure: wait for the remote, then re-step, with no cap on the re-steps;
//   - any other transient error no earlier row settles: the tackler decides;
//   - an interrupted step under the re-invoke policy, below the repair cap: re-step;
//   - an interrupted step under the hand-back policy: hand back;
//   - a producer, bootstrap or unseeded error, an interrupted step over the repair cap, or a blocked stop:
//     the tackler decides;
//   - anything else: hand back.
//
// Only `git-transport` and `github-api` stops are re-stepped with waits, for as long as they stay network-class.
// The bounded rows settle their own classes, and every other class goes to the tackler.
// The waits start at 15 s, double with each re-step of the stop and stop growing at `Deps.NetworkWaitCeiling`.
// While the driver waits one out it keeps a `DriveWait` record at `Deps.WaitRecordPath`.
// The landing-halt hand-back and precondition-unmet rows only hand back; they never resume a run.
// A landing re-run reads the halt's kind from the status, never its reason, and leaves a `landing-rerun` settle record.
// The visit of the row is the run of history entries at it that ends at the halt entry, cut at a goto onto it.
// A later landing halt in the same visit reads that record and is handed back, across a driver restart too.
// The halt it re-ran stays in the row's history, so it still counts toward the row's third halt.
// A recipe's told `GotoGuard` rejects a tackler verdict whose goto it refuses or cannot decide.
// An arbiter resume whose outcome carries a board note goes on only once `ArbiterSeam.FileNote` has filed it;
// a failed filing hands back.
//
// The bounded rows read no class from other error text.
// Their sources are the stop's transient class, its halt entry's Stuck cause and the bounce-budget prefix.
// Their bound is the one `stopclass.Settle` gives for the class and `CountAtRow`'s counts, at every autonomy level.
// Those counts include the stop itself.
// The step loop of a Go-driven run re-steps none of the bounded transient classes, so each re-step of one is counted.
// A re-step within the bound sends the parent no notice.
// Its settle record carries the class, which the next count at the row reads as one of lym's settles.
// A stop past the bound is handed back with the table's verdict.
//
// A tackler or arbiter prompt can refuse a stencil board copy a newer build wrote.
// The call's error is then a `stencilstore.NewerBoardCopyError`.
// On it the driver hands the run over to a fresh driver of the on-disk build, at any stop.
// It hands back instead when `HandOver` is unwired.
// It also hands back when the on-disk build is unreadable or is the running build.
// It also hands back when the settle records cannot be read, or the hand-over cannot be recorded.
// So does a stop whose key already has a recorded hand-over under that build.
// Every other error of those calls hands back.
//
// The settle records at `shedrun.SettleRecords` hold one line per action taken at a stop.
// The repair cap, the one hand-over per build and the open tackler and arbiter attempts are counted from them,
// so a restarted driver keeps every cap.
// `Deps.RecordSettlement` receives each record once it is appended, which lets a wiring make a hub event of it;
// the driver imports no event package itself.
//
// # Stops and halts
//
// The driver gives each stop it steps an identity, kept in the stop record at `Deps.StopRecord`.
// It closes the record's open stop before each step and opens a new identity when the step ends in a stop.
// A step handed an arbiter attempt keeps the open stop until its envelope is read.
// The stop then closes unless the envelope refuses the attempt.
// A refused attempt is handed back at the stop the status shows.
// It keeps the judged stop's identity and class while the status still shows that stop.
// With the status unreadable or absent it is handed back at the judged stop.
// A restarted driver that finds the record's stop open at the run's stop key takes that identity over;
// at a halted run with no open stop at its key it opens a new one before its first step,
// so a driver that died before writing the record still counts the stop.
// When the record is unreadable, the found stop takes the identity the newest settle record at its key carries,
// and a new one only when no settle record names it.
// With the settle records unreadable too, the driver opens none before its first step.
// Every settle record of a stop carries its identity, its settlement-table class and the history index of its halt entry.
// A precondition-unmet halt has no halt entry when `Deps.PreconditionHaltsLeaveNoEntry` says so.
// A stop handed over to a newer build takes the stale-build class, which counts as no halt.
//
// `CountAtRow` computes the halt count at a row and lym's settles of a class there, over the run's whole history.
// A hand-back reads the verdict from `stopclass.Settle` for the stop's class and those counts.
// It records the class, the verdict, the count and the halt key on the stop record.
// When the stop left a history entry, it records the same four on that entry through `Deps.RecordHalt`.
// Its notices carry them as `class:`, `settle:`, `halts_at_row:` and `halt:` stamps.
// A verdict of lym is handed back as `orch`, since lym did not settle the stop.
// A stop outside the table, such as a wait by design, records and stamps none.
// A stop handed back because its facts could not be read takes the unnamed class when it reads no class without them,
// so its hand-back is stamped and counts as a halt at its row.
//
// # Seams a recipe fills
//
// The step, status, run-lock, envelope, report, pause, hand-back, tackler, open-attempts and clock seams are required.
// The rest are optional, and an unwired one only removes rows or agents from the table, `Wait` excepted:
// `Arbiter`, `Arbiter.JudgesFirst`, `HandOver`, `Tamper`, `StartCheck`, `HandsBack`, `Watched` and `BoardSync`;
// also `TransientLandingHalt`, `CommitRecords` and `WriteFrictionNote`.
// An unwired `Wait` removes no row: the driver then waits on the real clock before a re-step.
// A stop a removed row would have caught meets the later rows unchanged.
// No unwired seam adds a resume path: a tackler escalation with no arbiter hands back.
//
// # The hand-back
//
// A hand-back writes a markdown stop report, sends the parent its notices and parks the run.
// A notice that asks a question or says the run stopped names the stop's own reason,
// so the parent reads what halted the run also when no agent wrote a question for the stop.
// No notice is queued when no orch strand is recorded.
// While a batten watches the run, the batten announces a plain stop.
// The driver still names a blocked stop the tackler or the arbiter was asked to judge.
// Batten still sends its own notice once the run parks, so the parent hears both at such a stop.
// An arbiter call that fails, as when the arbiter does not start, hands back with a question to the parent.
// The question names why the arbiter did not judge the stop, and goes beside any parent notice relayed.
// A done run that reported friction `failed` is reported but never parked.
//
// # The tackler
//
// The tackler is a cold agent, spawned through shuttle for one stop from the shed stencil `shed-template-tackler`.
// Each spawn is counted against the spawn budget before the agent starts.
// The call renders the tackler's prompt before it records the attempt,
// so a render failure records no attempt and spends no spawn.
// Its verdict is `resume`, `hand-back` or `escalate`; a resume is checked against the status and the goto rules.
// The stop is handed back with the cause when the agent timed out, died, or left no verdict or an unreadable one.
// Once the call reads a verdict file, it ends the tackler's strand;
// a strand that fails to end is logged and the verdict stands.
// The tackler's own hand-back goes to the arbiter before the run's parent where `ArbiterSeam.TakesHandBack` is set.
// The arbiter is handed the tackler's verdict file, and the question of its hand-on or refusal ends with the tackler's.
// A hand-back the call made itself, as on a timeout, goes to the parent.
// A tackler switched off, or a spawn budget spent, hands the stop back without a spawn.
// A recipe that sets `TacklerDeps.Snapshot` has the driver refuse a verdict over a tampered tree.
//
// # The shed config module
//
// `shed.yaml` holds the defaults every shed-driven recipe inherits.
// `batten.yaml`'s keys of the same names are an `Override` of them,
// and a loom recipe's own values come through its profile block's `shed` object.
// In an `Override` an empty string, a zero and a null inherit.
// A set `shed.tackler_max_spawns` or `shed.arbiter_max_spawns`, zero included, wins, since zero turns that role off.
// `CheckOverride` and `CheckLocalOverride` refuse a bad value in any layer.
package sheddriver
