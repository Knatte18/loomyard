// chasedoc.go holds the package documentation's sections on a run that stands still:
// the run notices, the piecer, the nudge, the wait reminders, the knock-off posts and the stall chase.

// The run notices:
//
//   - On each probe tick dobby reads the child of every non-cancelling run through Deps.RunNotices
//     whose batten state is running, paused, or a halt at one of its own batten rows, which can leave the child running on.
//     It sends the notice the child's condition calls for: a dead driver, a provider usage limit,
//     an API error stall, or every agent idle for the quiet window.
//     A nil RunNotices.ReadChild sends none.
//   - The idle clocks leave out machine sleeps and paused intervals,
//     so a sleep or a pause can delay a notice and never raise one earlier.
//   - A notice goes once per episode.
//     A dead driver's episode ends once it reads alive, so a next death that stands the grace is noticed again.
//     The marker RunNotices.MarkerPath names keeps the keys,
//     and the state record keeps the child's state and when its driver was first read dead,
//     so a re-exec sends no notice twice; LiveNotices reads the marker's still-live ones for a view of the run.
//   - RunNotices.Post tags each notice with the run's slug, so a newer notice replaces one the orch has not read.
//   - A notice a piecer takes, as the piecer below says, is neither posted nor batched.
//   - A quiet notice whose idle stall goes to the dobby's nudge, as the nudge below says, is held back for that nudge:
//     it is neither given to a piecer, posted nor batched.
//     It goes on at the first probe tick of its episode that reads the nudge as no longer taking the stall.
//   - A notice whose delivery reads batched, as the batched report below decides, is recorded and not posted.
//   - While an anchor change stands no notice goes.
//
// The piecer:
//
//   - At every autonomy level each run notice, bar a quiet one whose idle stall the dobby's nudge takes,
//     and each chase of an operational stall of the run's child go to a piecer in place of the orch.
//     A halt handed to the orch, an agent's open question and a batten run's own stop are chased to the orch as before.
//   - Each stop gets its own piecer, a cold agent started through Piecer.Shuttle from the stencil `beam-template-piecer`,
//     on the model beam.piecer names, read from the dobby's own beam.yaml at each start, for beam.piecer_timeout_min.
//     Its launch caps its context at 100k tokens, so the provider compacts it before it grows past that bound.
//     Its prompt names every verb the piecer settles with: a resume, a respawn, the nudge, a goto and a hold.
//   - The piecer's nudge verb is a creel post that waits for the agent's reply and prints it.
//     It waits half of beam.piecer_timeout_min,
//     capped at the piecer's keep-warm cap, read through Piecer.KeepWarmCap, and at 55 minutes.
//   - A stop whose child has moved on is dropped before its piecer starts or is replaced, and before the stop goes on.
//   - The state record keeps each piecer in flight, so a re-exec settles it.
//     A chased stall gets no knock-off post while its piecer works.
//     The record carries the piecer's strand name, and PiecerRun reads from it the one run that strand may act on.
//   - A verdict file that is no YAML, such as one whose unquoted why holds a colon, is read line by line by its keys,
//     so a format slip in the piecer's free text never hands its stop on.
//   - A settled verdict records a lym-settle event with the piecer as actor and its why,
//     batched as the batched report below decides, or else posted as a `[dobby piecer]` line.
//   - An escalate, a verdict that does not read, a piecer past its deadline, moved out by its waits at a usage limit,
//     and a piecer ended because its line never started whose replacement does not start
//     send the stop's own line on to the orch with the piecer's reason, and its run-notice or chase event as a wake.
//     A chased stall's next chase counts from that hand-on.
//     A line that fails is tried on later ticks and dropped after three.
//
// The dobby's nudge:
//
//   - At every autonomy level an idle or row-overrun stall whose chase falls due goes first to the dobby's own nudge.
//     The nudge is a creel question tagged with the run, sent through KnockOff.Nudge.
//     It goes to the agent the run notices read with the newest activity on the same tick.
//     With no agent read, no seam, or a send that fails, the stall goes on as before.
//   - On each probe tick after it, KnockOff.NudgeReply reads what came of the nudge, and the stall waits
//     ten minutes, net of machine sleeps and pauses, for the run to move.
//     A nudge creel records unanswered or returns ends the wait at once.
//   - A run that leaves the row visit after the nudge, before the stall goes on, records a lym-settle event,
//     batched as the batched report below decides, or else posted as a `[dobby nudge]` line.
//     A run that stops running records none.
//     A stall that stands goes on to the piecer, or the orch, with its line ending in the reply or its lack of one.
//   - While the quiet run notice of the idle episode is held back it spends no piecer,
//     so the episode reaches a piecer only through its stall.
//   - The knock-off memory keeps the nudge of the child's current row visit, so a re-exec does not nudge twice.
//     A visit gets one nudge: a later stall at it goes on with that nudge's outcome once the nudge's wait has ended.
//
// The wait reminders:
//
//   - A child running at a row of WaitReminders.Rows with no pause covering it is in a wait.
//     The rows are only those a text reply of the operator ends.
//   - A child running at a row of WaitReminders.NoteRows gets one user note, closed once it leaves the row or listing.
//   - While WaitReminders.Away reads true, a wait as old as WaitReminders.Interval gets one reminder line
//     through WaitReminders.Post, and each further interval brings another.
//   - Each halt's knock-off post the state record holds open is reminded of the same way,
//     without the line prefix the Slack relay mentions the operator on, until its end event removes it.
//   - So is each knock-off another sender posted to the hub's Slack program about a listed run, such as an orch's
//     `held` or `merge ready` line, read from creel's log through WaitReminders.RelayPosts.
//     It is recorded once per header: kind, slug and a halt's key.
//     A held line ends once no pause covers its run; any other once its run stands at another stop or row visit.
//     A run no longer listed ends its posts, and the first scan reads from its own time on.
//   - A nil WaitReminders.Post or RunNotices.ReadChild checks nothing, and an anchor change stops the check.
//   - These reminders go to Slack; the ones that go to the orch, of holds and of stops, are told in `holdreminder.go`.
//
// The knock-off posts and the stall chase:
//
//   - On each probe tick dobby watches, at every autonomy level, every non-cancelling run that is running,
//     or halted at one of its own batten rows: its batten status is blocked, failed or awaiting.
//   - A run halted at a batten row, such as Worktree-Create, Land or Worktree-Teardown, is read as its own stop:
//     its halt facts come from its stop record through KnockOff.BattenHalt, and its driver lock is its batten driver lock.
//     Any other run is read as its child, whose driver lock KnockOff.ChildDriverLock reads.
//   - The child read carries the halt facts the hand-back of the child's current halt recorded.
//     A halt whose verdict is operator is posted once, by its halt key, through KnockOff.Slack to the hub's Slack program,
//     as one line opening `[operator] knock-off <slug> <key>:`; the post does not depend on a recorded orch strand.
//     A halt of class operator-step, or of a run under an approved goal, gets the user note OperatorStepNote names instead.
//     KnockOff.HoldOperatorStep files that note on each probe tick, also when no hand-back reached the relay.
//     Under an approved goal each open user note the goal waits for holds the project, and gets one post of its own.
//   - A stall is a halt whose verdict is orch and still stands, a running child whose driver is dead,
//     whether or not it reached its respawn cap,
//     or a question a run's agent asked in creel, read through KnockOff.Questions, that is neither answered nor settled.
//     A stall that stood `beam.halt_chase_min` minutes gets a `[dobby chase]` line through KnockOff.Orch;
//     a question stall's chase line goes through the same seam, and QuestionChaseID reads its question id;
//     a halt whose decision record was written after it names `lym loom resume`,
//     or `lym batten run <slug>` from the prime for a batten run's own stop, since a loom resume resumes only the child.
//   - A stall that still stands `beam.halt_chase_min` after its last chase is chased to the orch again,
//     and again after each further interval; each line sent again ends with its count and the first chase's time.
//     The first chase may go to a piecer or wait on the dobby's nudge, and none goes while a piecer works on the stall.
//   - A stall is posted to Slack only when the orch answers nothing, whatever the stall's kind.
//     KnockOff.OrchReading reads the orch while a chased stall stands: it is silent while it is down or holds unread mail.
//     A silence of `beam.halt_chase_min` awake minutes gets one post in all, made for the first stall
//     that has stood that long past its second chase, naming that stall and how to bring the orch back.
//     The silence ends once the orch is live and has read its mail, and a later one gets a post of its own.
//     An orch that reads its chases and leaves the stall standing is chased on, and nothing is posted.
//     A chase that finds no orch strand counts as sent, but it writes no chase event.
//   - The orch answers a chase with `lym beam chase-wait <slug> <stall-key> --until <time>`,
//     which RecordChaseWait keeps in the run's entry of the state record:
//     the stall is neither chased nor posted until that time, and is chased again once it passes if it still stands.
//   - Every chase and knock-off post of a batten run's own stop names the batten run as what stands.
//     But for a question's chase and a silence's post, its way forward names `lym batten run` or `lym batten goto`.
//   - An arbiter stall is a halted stop whose newest arbiter attempt at its stop key, read through KnockOff.Arbiters,
//     has no envelope and recorded no strand or is past its deadline, while no driver holds the stop's driver lock
//     and no arbiter strand of the run reads live through KnockOff.ArbiterLive.
//     It is chased once it has stood the driver-dead notice's start grace of awake time, with no `beam.halt_chase_min` wait.
//   - An unsettled-halt stall is a halted stop with no settle stamp, no driver holding its lock and no live arbiter strand.
//     It is chased once it has stood `beam.halt_chase_min` of awake time; no declared wait holds a halt off.
//     The chase line of an arbiter or unsettled-halt stall names the stop, since when it stands and its way forward:
//     `lym loom resume`, a `goto` or a circling verb, or at a batten row `lym batten run` or `lym batten goto`.
//   - A running run stands in a declared wait while it is parked, or while its child runs at a row of WaitReminders.Rows
//     or KnockOff.AwaitRows, or at a row whose task worktree's records KnockOff.DeclaredWait reads as a wait:
//     the plan-ahead record's park mark, or a landing that an action holds.
//     A declared wait holds the idle and row-overrun stalls off, and no halt.
//   - An idle stall opens on the probe tick the quiet run notice's condition holds for the run,
//     every agent idle for the quiet window with its driver alive and no wait live, in no declared wait.
//     It is chased `beam.halt_chase_min` of awake time after it opens; a zero quiet window opens none.
//   - A gate stall is a hold of the run past the gate-hold notice's bound,
//     and a verify stall a verify of the run's task worktree, read through KnockOff.VerifyMarker,
//     running past `beam.gate_hold_min` of awake time since it started.
//     Each is chased on the probe tick it opens.
//     A `beam.gate_hold_factor` of 0 opens no gate stall and leaves the verify stall on.
//   - A row-overrun stall is a running child standing at one row and history length past the row's bound,
//     less machine sleeps and pauses, in no declared wait;
//     it is chased `beam.halt_chase_min` of awake time after it opens.
//     A run the quiet notice's read finds at work opens none:
//     a live registered gate process, cold fixer or verify, or an agent mid-turn.
//     The row's time still counts, so the stall opens on the first probe tick after the work ends.
//     A run at work keeps its chased row-overrun stall, neither chased nor posted, so it is not reopened unchased.
//     A failed read of the child, its pause, its driver or its agent runs, and a driver that reads dead,
//     keep the recorded row-overrun stall and open none.
//     A failed read of the session states reads no agent as mid-turn instead.
//     The bound is three times the median per-run time of the phase holding the row,
//     over the landed runs of the run's recipe in the last 30 days, and never under 60 minutes.
//     A phase with fewer than 5 such runs, a recipe with no phases and a row no phase holds take 180 minutes.
//     The medians come through KnockOff.TimingMedians and KnockOff.RowPhase; State.TimingMedians keeps them with their time.
//     They are computed again once 6 hours old, and only while a row has stood 60 minutes;
//     a failed computation keeps the earlier ones.
//   - A failed read of a declared wait, of the quiet notice's inputs, of the gate holders or a hold's task worktree,
//     or of the verify marker keeps the recorded stalls of the kinds it decides.
//     No stall of those kinds is chased on that tick.
//   - An arbiter stall, an unsettled-halt stall and a running child's stalls count their chases and their post in awake time.
//   - Each stall takes a place when it opens: the stop the run stands at, by row, history length and repeats,
//     or the row a running child stands at, by row and history length.
//     A chased stall that stands and no pause holds covers each stall at its place not yet chased:
//     the covered stall is recorded as covered, and is neither chased nor posted.
//     A chased idle or row-overrun stall covers only another idle or row-overrun stall;
//     one under a wait covers none, since the wait answers that stall alone.
//     Once nothing covers a stall its chase interval counts anew from that tick.
//   - A pause lym set on its own judgment, whose covering entries all carry a lym reason and no hold reason,
//     is a stall of its own: it opens once the pause has stood the quiet window of awake time,
//     and is chased `beam.halt_chase_min` of awake time later, naming the reason, `lym tender resume` and `pause --hold`.
//     The orch's hold, the operator's pause or any pause someone chose opens none.
//   - A pause covering the run, the orch's hold among them, holds each other stall: it is neither chased nor posted.
//     One not yet chased, or first read after the lift and begun before it, counts its interval from the lift,
//     and one already chased is chased again an interval after the lift if it still stands.
//   - State.Runs keeps each run's open posts, its stalls with their chases, when a pause last covered and left it,
//     and the waits the orch set on its chases, and State.OrchSilence the orch's silence and its post,
//     so a restarted dobby sends no post or chase twice.
//     A post ends when the run leaves its halt.
//     A halt stall ends at any transition, a driver stall at a revive and a question stall at its answer or settle.
//     An arbiter or unsettled-halt stall also ends while a driver holds the lock or an arbiter strand reads live.
//     The memory outlives a pause, a cancel under way,
//     and a failed read of the child status, the stop record or the pause record.
//     It ends with the run's state entry, once the run is done or left the listing.
//   - While the dobby watches any run and KnockOff.Reach reads the orch's slack button off or no operator configured,
//     one warning per episode naming `lym slack` goes through Deps.Notice.
//     A reading that reaches the operator ends the episode, and so does a listing with no run to watch.
package dobbyengine
