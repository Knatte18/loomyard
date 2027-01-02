// Package dobbyengine is the engine of dobby, the daemon that drives the batten runs of one beam worktree.
// It runs behind the hidden `lym beam dobby` verb, one process per beam worktree on its owning machine.
//
// The prime is the root beam: its dobby's slug in Geometry is empty, and any other beam's dobby carries its beam's slug.
//
// "The nearest live orch" names where the dobby's run relay sends the dobby's lines.
// That is the orch of the dobby's own worktree while its strand stands, even when it reads as down.
// Otherwise it is the nearest live orch up the beam chain, else the prime's.
//
// The package holds:
//
//   - Geometry is the absolute paths and names the engine is told.
//   - State is dobby's tolerant JSON record under the worktree's `.lym/beam/` directory.
//     A record that does not decode reads as absent with one Warn, so a hand-damaged file never wedges the beam.
//   - The PassExit codes are what a `lym batten run` pass exits with for a refusal dobby reads by code.
//   - EnsureLive starts the dobby of each worktree it is named, only when Live reads its lock free.
//     It reports per worktree and is idempotent.
//     It refuses a worktree whose owner reads as another machine, naming `lym adopt root` or `lym adopt <slug>`.
//     The engine compares no machine name: it is told each owner judgement as a flag.
//     It refuses a worktree with an anchor change standing, and a beam whose landing hold stands.
//   - Config is beam.yaml, loaded strictly because dobby only ever runs inside a hub.
//     Its `beam.adopt_fix_tries` key is never read by dobby itself.
//     Its `beam.autonomy_cells` key holds the operator's overrides of single settlement-table cells,
//     one `<action>@<level>` entry each, and a load passes over it.
//     CheckAutonomyCells refuses an entry its row does not allow, in any config layer.
//   - Run is the daemon loop, with every seam it reads in Deps.
//   - `dobby.log` holds the dobby's own lines only, and only the holder of the dobby lock rotates it.
//     ReadLog reads it back into dated entries, the rotated file included, a start's naming the lym build it began on.
//   - BuildView is the View of one dobby a reader outside its process sees, built from what it is told.
//
// The loop:
//
//   - The lock at Geometry.LockPath is the one decision whether this process is the dobby.
//     A lock that stays held returns ErrDobbyRunning.
//     Once it holds the lock it moves into a scope of its own capped at `beam.dobby_memory_max_mib`, through Deps.Confine.
//     A fresh start logs the OOM kill that ended the dobby its state record names, read through Deps.OOMKills.
//   - A beam dobby ends when its worktree is gone, after it ends the worktree's session through Deps.EndGoneSession.
//     That ends every agent in the worktree, and it stops each driven beam's describer, which runs in that beam's session.
//     It tests for the worktree's `.git`, never for its root, since every state write recreates the record's directory.
//     The prime's dobby never takes the exit.
//   - A provider can drop the line that gives an agent its task, which leaves the agent idle until its deadline.
//     Before the deadline, and with no output written, a board-tidy, describer, friction reflection, piecer or triage agent
//     whose session read idle, or holding a draft, for `agentLineGrace` with its line never started is ended,
//     and another is started over the same work.
//     At most `agentLineRestarts` such restarts follow each other with no line read as taken between them,
//     counted in memory, per dobby, for each agent kind, described beam and piecer stop; another dobby counts from zero.
//   - A beam dobby whose owner reads as another machine hands its runs over through the catch-up, archives
//     the beam's local tips and exits, unless a hold this machine wrote covers the beam's subject.
//     A failed step logs once per episode and keeps the dobby up to retry.
//     So does a hand-over waiting on a run's detached code worktree.
//   - A tick's failure is logged once per episode and the loop goes on.
//   - No remote call sleeps the machine's wait on a host while the loop works between two sleeps of its own.
//     Such a call is refused, and a later probe or catch-up tries again.
//     A pass in flight runs in the same process, so its calls are refused too meanwhile.
//   - Between ticks the binary check re-execs onto a changed lym binary once no pass is in flight, holding new passes.
//     A hold lasts a fixed bound at most; a further deploy or failed stat restarts the bound.
//   - A pass that exits PassExitPanicked owes a re-exec once no pass is in flight, holding new passes to the same bound.
//     The panicked run stays halted past it, and a task whose first pass panicked is not started again before the re-exec.
//   - A pass still in flight after a fixed limit is given up with PassExitOverdue and then handled as a panicked one.
//     The limit counts awake time alone and starts again after a pause over the run or a network wait.
//     Every tick judges it, a held one included, but one under a standing anchor change.
//   - Any existing path of Geometry.MoveRecords means an anchor change stands.
//     While it stands, a tick spawns no pass, starts no task, runs no tidy or landing step and sends no notice.
//     An owed full pass stays owed, and an empty list gates nothing.
//   - The log records changes only, each one line stamped with its time, and a heartbeat.
//     A re-exec logs no change it did not see.
//
// The passes:
//
//   - Each tick lists the runs whose parent worktree is this dobby's, from the prime's local batten status files.
//     It never reads the board for this, so a run whose task Land pruned is still driven through its teardown.
//   - A probe tick reads every run, and so does a tick that owes every run a full pass,
//     one after a tick that held its scheduling, failed to list, left out a run it had listed
//     or listed one that does not read or is set aside,
//     and one after a change of `board.json`, the pause records, the hibernate request or the runs directory.
//     Any other tick reads again only the runs whose status files, batten's or the child's, changed or whose pass exited.
//     A change the watch does not see, such as a ref a fetch moved, reaches an unchanged run at the next probe tick.
//   - A listed run with RunView.Unread set is left alone: it gets no pass, and one notice per episode names its file.
//     It keeps its state entry and its slot, and the tick goes on with the other runs.
//     A run with RunView.SetAside set, which could not be judged or whose code tip did not settle,
//     is left alone in the same way with no notice.
//   - Each listing is written to the Listing record at Geometry.ListingPath when it differs from the one last written,
//     stamped with the tick's time.
//     The record stands for a live dobby's runs only while its PID and start ticks name the process
//     its state record names.
//   - A run gets a pass only while batten's state is running and its Verdict is act.
//     A run never gets a pass while one of its passes is in flight, and a held driver lock reads as in flight.
//     A halted or paused run gets no pass until the orch or the operator resumes it with a hand pass,
//     bar the hand-back of a pause.
//   - A run whose pass panicked or was given up is halted by RunState.PassPanic
//     until batten's status file passes the mark's baseline.
//   - While a pause covers a run, the stop the run makes is its hand-back for that pause:
//     a stop other than the one it stood at when the dobby first saw the pause,
//     or that one when batten's newest history entry is no older than the pause, to the second.
//     Only a stop the pause caused is a hand-back: a paused stop,
//     or a failed or blocked one batten marked as a pause refusal.
//     An awaiting hand-off, and a failure or block the pause did not cause, stay stopped after the lift.
//     Once no pause covers the run, the dobby gives it a full pass while it still stands at that hand-back,
//     at the lift, at a start and on each probe tick, until it moves on.
//     The pass resumes it, and its child start passes `--no-wait`, so a driver that has not parked is retried later.
//     The episode lives in RunState.Pause, so a restarted dobby answers a lift it did not see.
//     A run held by an entry carrying a hold reason, the orch's hold, is never resumed this way.
//     That includes a hold set and lifted between two ticks, which the pause record's resumed entry shows.
//   - A done batten run is driven no further and takes no slot under `beam.max_runs`.
//     Nor is a cancelled one, whether or not its cancel kept its pair: it is owed no pass and leaves the state record.
//   - A continue pass needs the run at Run-Shed with no full pass owed and no lift to answer; every other pass is full.
//     The state record keeps a full pass owed until one exits 0.
//   - A probe tick alone gives no continue pass to a run whose child drives (RunView.ChildDriving):
//     the child's status reads running under its held Go driver lock, its run lock or its live driver records,
//     no parent lock record names its run, and the run's batten-watched marker is as a pass would leave it.
//     Such a pass would only find the child at work, so the next pass waits for a status write or another trigger.
//     Nor does it give one to a run whose child's halt is quiet (RunView.ChildHaltQuiet):
//     the child is blocked or failed, a pass saw the halt, spent its revive and sent its notices,
//     neither its binary re-step nor a resume re-step is due, and the same lock record and marker readings hold.
//     Either run gets the pass on a probe tick once its re-step is due.
//   - Each pass runs inside the dobby's process, and a tick follows its exit.
//     When the pass moved the run on, to another producer or a longer history, or refused to continue it,
//     that tick gives the run its next pass; a pass that yielded where the run stood gives none.
//   - A pass that exits as owned by another machine keeps the run's full pass owed and marks it owned elsewhere.
//     Dobby pauses nothing: it releases the parent lock record naming its child and owes the catch-up from origin,
//     and posts one notice per owner episode naming `lym adopt <subject>`.
//   - A covered pass, a pass a live batten driver of the run refused, or a pass its catch-up stopped, counts as no failure;
//     the third failure in a row with one error text posts one notice to the nearest live orch.
//   - A task is `draft` on the board until released; dobby starts it from an empty status or from a dead start's claim.
//     A task starts only when its dependencies are done or it starts ahead of them, its parent is this dobby's worktree,
//     no other machine owns it, no refusal awaits every start of its slug, no pause covers the hub or the slug,
//     and neither a park, its own or a project's, nor a reached budget of an approved goal above it holds it.
//     Starts stop while `beam.max_runs` runs the dobby drives are in flight; `beam.max_runs: 0` starts nothing.
//   - A beam's dobby turns auto and away off once at goal end: goal reached, limit, approval withdrawn, project done.
//   - The start step has the board file each evaluation an approved goal is due, and tells the orch each result once.
//     With auto on it wakes the orch of a still goal project, starts it anew outside a turn, then tells the operator.
//   - Starts also stop while the runs in flight on this machine across the hub fill `beam.hub_max_runs`,
//     whose value only the prime's config stack decides; `beam.hub_max_runs: 0` starts nothing in any worktree.
//     The count adds this dobby's runs in flight to the other hub dobbies', read by Deps.HubSlots, under one slot rule.
//     A dobby reads the hub at most once in its resume of parked runs and once in its start step,
//     and starts or resumes up to the slots each read left free.
//     Its first pass is invisible to another dobby until the pass leaves a status file,
//     so dobbies that start before then can together pass the cap by up to the free slots each of them saw.
//     A hub read that fails holds the tick's starts and the resume of parked runs, and is logged once per episode.
//     The first start or resume held in an episode logs the count, and the first let through after it logs the resume.
//   - Ready tasks start in the order Deps.Tasks gives: dead starts, then the board's release queue, oldest first.
//     A held task keeps its place, so once nothing holds it, it starts ahead of every task released after it.
//   - A fast-lane project is an open project entry whose lane is `fast`.
//     Its dobby is the one whose beam starts its member tasks, the tasks whose project is that project itself.
//     While such a project has no run going, its ready tasks go ahead of dead starts and the queue, in queue order;
//     once one of them starts, the project's other tasks keep their places in the queue.
//     A run going is a member task's listed run, neither done nor cancelled and its entry not ended, or a pass in flight.
//     The lane changes only the order: every cap and hold still applies, and an open front task still goes first.
//   - A fast-lane project runs dry when each of its released tasks waits on a dependency, or it has none.
//     A run of it going does not hold the notice back, so the next task can be picked while the last one runs.
//     It gets one notice per dry episode naming it, the member tasks with a run going,
//     and each released task waiting with the entries it waits on;
//     its way forward is to pick the next task as the settlement table's `orch-choice` row says.
//     State.DryLanes keeps the noticed projects, so a restart notices none twice, and a failed post is retried each tick.
//   - While fewer than `beam.task_headroom` cgroup tasks are free, the tick starts no task.
//     The hold only delays starts, never a pass of a run already started.
//     `beam.task_headroom: 0`, a nil seam and a limit that does not read hold nothing.
//   - A start also needs a Claude account to admit it: once every other hold has let a task through,
//     the start step asks Deps.AdmitStart to admit and reserve its session, and a nil seam admits every start.
//     A refusal spawns no pass and sets no backoff; the task waits with StartState.AccountWait,
//     which the view shows with the account and its forecast, and the next tick asks again.
//     An error of the seam is a refused start.
//   - A first pass refused for a covering pause is no refused start and waits for the lift.
//     A first pass whose catch-up could not reach origin is no refused start either:
//     it owes the catch-up from origin, and the task starts once the catch-up succeeds.
//     It is a refused start when the dobby has no catch-up,
//     or when a catch-up has succeeded since an earlier such exit of the same entry.
//     With Deps.SyncBoard set, the dobby answers a PassExitBoardPushDeferred first pass with a board sync and a new start.
//     When the entry's previous first-pass exit was the same, the new start first waits out a backoff of at most idleCeiling.
//     A held lock is so waited out with no refused start and no notice.
//     Any other first pass that exits non-zero and leaves no status file is a refused start:
//     it gets one notice per refusal text and a retry backoff that doubles up to an hour.
//   - A front task is a task entry whose `front` is true, filed ahead of the worktree's other starts.
//     While one is open, the worktree starts no other task, and the view shows those behind it as `front_first`.
//     Deps.SettleFronts records an open front entry and runs the land action of one that landed.
//     Its RetriedFaultError is posted once it has lasted 15 awake minutes, and any other error of it at once.
//   - A released task whose slug has a finished run record carries the refusal in TaskView.StartRefusal,
//     except a done motif run of a task whose recipe resolves to raddle, which the start clears.
//   - Across machines only the owner machine's dobby of the parent runs.
//
// The slot rule:
//
//   - TakesSlot alone judges which runs take a slot, for `beam.max_runs`, `beam.hub_max_runs` and the view.
//     Its callers gather a run's SlotFacts, and it names the fact to read next while those read so far do not decide.
//   - A pawl run whose landing hold does not stand takes none, since it only waits on its members.
//     Nor does a run at Finalize whose landing an action holds, so the tasks the action waits on can start,
//     nor a review, which also starts ahead of all others past both caps.
//   - A run whose entry ended takes none either, whatever batten's state says.
//   - A parked run takes none while a dependency is pending, and then one only while a resume of it is in flight
//     or its batten or child driver lock is held or does not read.
//   - Another dobby's run is read from outside, where only a batten or child driver lock held or unread counts as a resume.
//
// The parked runs:
//
//   - A parked run is one runfsm judges Parked from its committed park mark.
//     Its verdict waits, so the pass planning gives it no pass at a start, a lift or a probe tick,
//     and the dobby's start after a hub start, a beam start or a hibernate wake leaves its session and window closed.
//     The run notices and the stall chase skip it, so it is never reported as a dead driver,
//     but for the resume cap's notice below, and one per wait on a project removed without landing, which never ends.
//     Its pair stays local and is no leftover.
//   - While Pending lists a dependency of its entry, the dobby ends its processes, its reed session and with it its window,
//     once per park, through Deps.CloseParked, which reads the committed park mark itself.
//     It closes none with a pass in flight, a held batten or child driver lock or a cancel under way,
//     and a failed close is retried.
//   - Once nothing is pending, the dobby resumes it before the start step starts any task.
//     The resume counts under the same beam.max_runs and beam.hub_max_runs, and waits while either is full.
//     It skips a run whose resume is in flight or whose batten or child driver lock is held,
//     one whose verdict waits on anything but the park, one a cancel is under way for, and one a pause or hold covers.
//     Each resume spawns the run's pass through Deps.ResumePass and takes a slot before the next is weighed,
//     so a parked run that finds no free slot is first in line for the next one.
//     A spawn that fails takes no slot and is a failing pass of the run.
//   - RunState.Park counts the spawned resumes, and the count resets once the run reads unparked or a dependency pending.
//     After Deps.ParkResumeCap resumes with the mark still committed the dobby resumes it no more,
//     and sends one dead-driver run notice naming the cap, posted or batched as the batched report below decides.
//     Its way forward is `lym loom goto --to <row>` to the run's own row in the task worktree, then `lym loom resume`.
//
// The paused runs:
//
//   - Each run a pause or hold has covered since before this process started gets its session back
//     through Deps.RestorePaused, once in the process.
//     The session gets a window that shows the pause and its reason, and no agent starts before the pause lifts.
//     A session whose agents are live, or whose paused window is open, is left as it is.
//     A re-exec is a new process, so it also restores a paused run whose session was taken down by hand.
//   - It leaves out a parked run, an ended one, one a cancel is under way for and one whose pair is not here.
//     It also leaves out a run another machine owns or an adopt hold holds, and one a driver still drives.
//   - A failed restore is retried on the next tick, until it succeeds or the pause lifts.
//   - The restore waits for the start's catch-up from origin, as all scheduling does.
//
// The plan-ahead start:
//
//   - A released task whose TaskView carries PlanAhead starts while its dependencies are still pending.
//     It is set when the task's recipe waits for its dependencies to land and needs no Discussion,
//     its `beam.plan_ahead` is on, and each pending dependency counts as planned.
//     The pending dependencies still hold the task's build: its run waits for them before it builds.
//   - No plan-ahead start goes while the plan-ahead runs number `beam.max_runs` or more.
//     They are the listed runs whose entry, not ended, carries a plan-ahead mark or has a dependency pending.
//     A run recorded as owned elsewhere is not one of them.
//     The plan-ahead first passes that left no run yet count with them.
//     Each plan-ahead start counts before the next task is weighed, and a held one leaves later tasks free to start.
//     The bound holds an open front task too.
//   - A refusal awaiting the slug's starts is posted for such a task as for any task nothing else holds.
//
// The leftover pairs:
//
//   - A listed run's pair on disk is left over, by kind, when no pass of it is in flight,
//     its driver lock is free and no cancel is under way, and its run is handed over, landed,
//     cancelled without the cancel keeping it, ended on the board, or a review halted at a row.
//     A paused run whose work reached its parent is not left over, since its Land is unfinished.
//     The teardown keeps a halted review's pair while its branch or pull request stands,
//     so the pair goes once both are gone, unless the operator resumes or cancels the run first.
//   - An orphan pair is one that no board entry or batten record names.
//     A worktree Claude Code made for a subagent, under a `.claude/worktrees/` directory, is no pair and never an orphan.
//     Only the prime's dobby reads them.
//     It is idle since the latest of first sight, last commit and last reading that found a process of its slug alive.
//     Once idle for half of OrphanGrace it is noticed, all pairs due at one reading sharing one notice, a line for each.
//     It is left over once it has stood idle for the whole of OrphanGrace and half of it has passed since its notice.
//     A failed notice is posted again at the next probe tick, and no pair is left over before a notice of it.
//     The record of orphan pairs keeps these times across a restart.
//   - Each tick hands every leftover pair whose wait ran out to one call of Deps.TearDownLeftovers,
//     with a retry wait that doubles up to an hour after each failure.
//     A pair the teardown keeps on purpose, reported by a PairKeptError with its reason, waits as a failed one does.
//     One in flight holds the binary check until it ends or, past the limit of a pass, is given up for a re-exec.
//   - The pair of a cancelled run whose cancel kept it stays, and each fresh start posts one notice naming it.
//
// The landing step:
//
//   - Each tick reads Deps.CanLand for the dobby's own beam, none for the prime,
//     and for each root-driven beam whose tasks it drives, which Deps.DrivenBeams lists:
//     the beam is flagged ready, or its recorded pull request is merged into its parent branch with every beam commit,
//     and nothing works under it.
//     A nil CanLand takes no step.
//   - A passing reading with no closed episode asks for the landing through Deps.Land,
//     which writes the land request the beam's pawl run consumes.
//     The own beam's episode is kept in State.Land and each driven beam's in State.DrivenLands.
//     A refusal or a failed post leaves the episode open, so the next tick acts again.
//     A reading that does not pass clears the episode.
//   - A reading that awaits the operator's review of the beam's pull request asks for no landing.
//     It posts one notice naming the pull request and `lym beam land <slug>`, and the episode stays open,
//     so the landing is asked once a later reading passes.
//   - A passing reading whose parent another machine owns asks for no landing.
//     It posts one notice naming the owner and `lym adopt <subject>`, and the episode stays open,
//     so the landing is asked once a reading passes with no owner, as after that adopt.
//   - While Deps.BeamReady reads true, the start step starts no task of the worktree,
//     and each open member of the beam gets one notice naming `lym batten cancel <member> --remove`.
//     A nil BeamReady holds nothing.
//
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
//
// The landing notice:
//
//   - `beam.pull_request`, `beam.land_notice`, `beam.autonomy`, `beam.run_watch`, `beam.window_placement`,
//     `beam.plan_ahead` and `beam.gate_host` are per-task settings, read only through LookupPullRequest,
//     LookupLandNotice, LookupAutonomy, LookupRunWatch, LookupPlanAhead, LookupGateHost and LookupWithSource.
//     LookupWithSource also names the place of the chain that set the value, or TemplateSource.
//     GateHostOverrides reads one place's own `beam.gate_host`, for each place it is handed.
//     The chain's places run up the board's project links, nearest first; the first to set the key wins, else the template.
//     A board entry's place reads its worktree's own files on this machine, then its run_settings' beam key.
//     For `beam.window_placement` it reads only its run_settings, since its worktree's files are its parent's at the fork.
//     A beam's place reads its worktree's own files; a beam not on this machine is passed over.
//     The prime's place reads the hub's beam.yaml in the board dir, the prime's tracked config, and the prime's local file.
//     A beam at the head marked for an end pull request lands by review whatever is set; its tasks read their places.
//   - `beam.autonomy_cells` is no per-task setting: LookupAutonomyCells resolves it per cell, nearest place first.
//     It reads only the tracked beam.yaml of each beam place on this machine and the prime's Bolt file,
//     never a board entry's place, a local file or a run_settings value.
//     A beam not on this machine, a parent the ParentOf walk left out (TaskSettingChain.AbsentParents)
//     and a file that does not read are unread places, which AutonomyCells.Reading hands to the settlement table.
//   - `beam.triage_cadence`, `beam.triage_types`, `beam.triage_quiet_min`, `beam.triage_batch_min`
//     and `beam.triage_batch_count` are per-task settings read through LookupTriage, or LookupWithSource for one key.
//     The cadence takes immediate, batch or off, and the types a comma-separated text naming at least one label.
//     The quiet and batch minutes take a whole number of at least 1, and the batch count one of at least 0.
//     `beam.triage_wait_h` stays worktree-wide: each dobby reads its own worktree's value, and the orch its own.
//   - `beam.account` and `beam.task_account` are per-task settings read only through LookupAccount,
//     LookupTaskAccount, LookupOrchAccount and LookupWithSource.
//     Each takes `auto` or a letter A to Z; an older build's `default` reads as `auto`.
//     Its account number from 1 to 26 is answered in plain decimal and reads as the letter at that position,
//     while a larger number is refused.
//     `beam.task_account` also takes "", which sets nothing.
//   - A task's account is its worktree's pin on this machine, which the caller tells as the chain's Pin.
//     Failing that it is, nearest place first, a board entry's account field,
//     or the prime's or a beam's `beam.task_account`, else that place's `beam.account`.
//     An orch's account, the prime's or a beam's, is its own `beam.account`, else the nearest place above's;
//     `beam.task_account` never reaches an orch.
//     A board entry's worktree files never set either key.
//     A beam not on this machine stops either lookup with an AccountBeamAbsentError naming the beam and the ways forward.
//     Each lookup also names the place that set the value: the pin, a file, a board entry, or the template.
//   - LookupAutonomy answers an AutonomyLevel: off or on. An older build's halts and full read as off and on everywhere.
//     Its unattended, false and true are refused, naming the level to write in their place.
//     ReinterpretAutonomyOffOn and ReinterpretProfileAutonomyOffOn carry a hub's files to the current names,
//     RenameRunSettingsValues the board entries, RenameWorktreeValues a worktree's own beam.yaml,
//     and CarryAutonomyLevels the local layers.
//     ReinterpretAutonomyOffOn and RenameWorktreeValues also fold the beam.autonomy_cells entries:
//     they rename halts and full cells, and drop those of removed rows and of verdicts their cells no longer allow.
//     The reinterpretation marker of AutonomyOffOnReinterpretationID beside a beam.yaml says its cells use the current names.
//     In a file without it that still holds a retired beam.autonomy value or an earlier level name,
//     an off cell is one of an earlier level off that is gone, and it is ignored and dropped.
//     RenameWorktreeValues drops it in the call that renames that file's beam.autonomy.
//     ReinterpretAutonomyOffOn, which renames halts and full alone,
//     drops an off cell only from a file that still holds one of the two.
//     A file without the marker that holds neither reads as current.
//     A rewrite cut off before its marker can so be made again.
//     Every path that checks the key takes the two levels alike and refuses any other value, naming them.
//   - Each tick reads Deps.LandNotice for each listed run ahead of its Land row and remembers the reading.
//     A failed read keeps the last reading and is logged once per episode; a nil LandNotice reads every run as off.
//   - A run seen past its Land row that dobby remembered ahead of it with `beam.land_notice` on owes one line
//     through Deps.Notice to the nearest live orch.
//     A run whose `beam.land_notice` read off owes none.
//   - A remembered motif run that landed owes one line saying its entry is now a Sketch, which runs only once promoted,
//     and a remembered run that left its entry a dossier owes one saying so, since the operator judges it.
//     Either line goes whatever `beam.land_notice` reads, and replaces the landed line.
//   - A remembered run whose landing changed no code path on its parent branch owes its landing line
//     whatever `beam.land_notice` reads, since none of its work landed.
//     The line names the run's committed change description in the run's records and the verb that restores it.
//   - A landed line asks the orch for nothing: a member landing under a recorded pull request gets the description rewrite.
//   - An owed line stays in the state record and is posted every tick until a post succeeds.
//   - A landing line whose delivery reads batched is recorded as a batched landing event and not posted.
//     Its memory is dropped only once that append succeeded; a failed one posts the line at once.
//     A Sketch or dossier line, the line of an empty landing and the line of a run that ended without landing are hand-backs,
//     so each always goes at once.
//   - A run first seen past its Land row gets no line, and a done board entry owes none by itself.
//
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
// The archive tag expiry:
//
//   - Only the dobby wired with Deps.ArchiveTagExpiry.Expire, the prime's, runs it, right after the board squash.
//   - An attempt is due once per UTC day, and State.ArchiveTagExpiry keeps the last start, the day that ended
//     and the last outcome with its day.
//   - A due attempt starts only with the origin retention on, which Deps.ArchiveTagExpiry.Enabled reads,
//     the root not read as owned by another machine through Deps.Owner, and no hub pause.
//   - An attempt that listed origin's tags and branches ends the day whatever the outcomes of its deletes.
//     One that could not list them, or a pause or a shutdown stopped before its deletes, is tried again at most hourly.
//   - The verb runs in the background, one attempt at a time, and its outcome is finished at a later tick.
//     The binary check waits for an attempt in flight, so a re-exec never cuts one short.
//   - A finished attempt writes one dobby log line naming its outcome.
//     It records one event when its outcome differs from the last attempt's or that one started on another UTC day.
//     The event names the outcome and the counts of tags deleted, kept and refused.
//
// The login keep: only the dobby wired with Deps.Logins.Accounts, the prime's, runs it.
// It tells the orch once of each account whose login runs out soon or ran out.
//
// The farm thread watch: the prime's dobby tells the operator once of each change in the threads farm gate records name.
// The line goes to Slack while the operator is away and Slack reaches them, else to the orch through Deps.Notice.
//
// The held lock watch: the prime's dobby tells the orch once of each lock below Deps.LockDir held for 10 awake minutes.
// It leaves out a lock its holder marked as lasting, ends no holder, and tells nothing while the dobby's loop blocks.
//
// The description rewrite:
//
//   - A beam's dobby whose Deps.BeamDescribe.Record is set records each landing into its own beam as one to describe.
//     Deps.RunParent names the beam a run landed into.
//     A root-driven beam runs no dobby of its own, so the dobby that drives its tasks rewrites its description.
//     With Deps.DrivenDescribe set, that dobby records each landing into a beam Deps.DrivenBeams lists as one to describe,
//     and keeps the beam's landings and agent in State.DrivenDescribes.
//     It drops the record of a beam it no longer drives.
//     While the beams it drives do not read, it counts no fresh landing, for the board tidy either, until they read.
//     A landing that waits on a board-tidy agent in flight is described once the tidy settles.
//   - While the beam's pull request read finds one recorded,
//     Deps.PullRequestRecorded for the own beam and the beam's DrivenDescribeDeps.PullRequestRecorded for a driven one,
//     dobby spawns the describer agent over the landings to describe, unless one is in flight.
//     The agent rewrites the beam's description whole.
//     It reads the recorded one, the beam's commits and every member pull request.
//     Its one output is a draft under the beam's `.lym/beam/describe/`, named by its UTC timestamp.
//   - Landings counted while no pull request is recorded are dropped;
//     an unreadable landing record keeps them until it reads, logged once per episode.
//   - Once the draft passes the beam's Findings seam,
//     Deps.BeamDescribe.Findings for the own beam and DrivenDescribeDeps.Describe.Findings for a driven one,
//     dobby ends the agent.
//     It records the draft through the beam's Record seam,
//     which replaces the beam's description, commits it and updates the pull request.
//   - A spawn that fails, a record that fails, and an agent with no passing draft by its timeout
//     leave the recorded description standing.
//     Dobby posts one line to the nearest live orch naming why, and the next member landing rewrites the description again.
//     A record that committed the description but not the pull request update posts the way forward `lym beam pr update`.
//   - An error of the description step is logged once per episode and holds no other step of the tick.
//   - The prime's dobby rewrites no description of its own, only those of the root-driven beams it drives.
//
// The done-run clear:
//
//   - Each tick with no anchor change standing removes the records, scratch and task branch of each listed run
//     whose batten status reads done, through Deps.ClearDoneRun,
//     so a finished run never refuses a later start under its slug.
//   - A run is cleared only when no pass of it is in flight, its driver lock is free, its pair is gone,
//     and none of its landing notice, its board-tidy count and a watch line is still owed.
//     A run whose watch entry holds no level waits too, as does every run on a tick whose watch step failed to record.
//     The clear drops the run's watch entry.
//   - A failed clear is logged once per episode and never fails the tick.
//
// The catch-up:
//
//   - CatchUp brings this machine's view of its runs up to origin's after an absence, before any act rule answer.
//     It acts through the seams of CatchUpDeps, so the package imports no fabric or teardown package.
//   - A run owned here that is Ahead of origin gets PushOwed.
//     A run owned elsewhere gets HandOver, naming its owner.
//     A run whose code worktree has a detached HEAD lym did not make gets neither:
//     owned here and Ahead, or owned elsewhere, it is listed as Detached, so it fails nothing,
//     and its push or hand-over waits for a later push or catch-up once its branch is checked out again.
//     Outside a beam's own hand-over, the checkout owes no catch-up by itself;
//     a `lym batten run` pass of the run hands it over through its own catch-up.
//   - CatchUpReport lists the runs pushed, handed over, detached and owned here.
//     Every listed run counts as touched.
//   - The dobby posts one notice for each run a successful catch-up lists as Detached.
//     It posts again for that run only after a catch-up stops listing it.
//   - A detach is also told to the run's parent by a `lym batten run` pass whose catch-up lists its run.
//     So do a pass the dobby schedules without a catch-up, which reads the code worktree itself, and `lym adopt`'s.
//     Through CatchUpDeps.NoticeDetachOnce they and the dobby post one notice per detach between them.
//     A pass that finds the run no longer detached, or a dobby catch-up that stops listing it, forgets the notice.
//   - An unreachable origin returns an error wrapping ErrOriginUnreachable before any run is acted on.
//     A failed push or hand-over is joined into the returned error and the other runs go on.
//     A nil seam is a wiring error returned at once.
//   - The dobby owes the catch-up at a fresh start, after a sleep, at a re-exec only while State.CatchUp records a wait,
//     when a run's pass exits PassExitOwnedElsewhere,
//     when it exits PassExitOriginWait, PassExitCatchUpRefused or PassExitBoardPushDeferred,
//     and when a first pass exits PassExitOriginWait that the catch-up can still answer.
//     Deps.CatchUp with no PullBolt means no catch-up.
//   - While the catch-up is owed the tick spawns no pass, starts no task, takes no landing step and runs no tidy step.
//     A failure retries with a doubling delay and records State.CatchUp as a CatchUpWait,
//     which keeps when failures of its reason began and whether its notice went out.
//     A refused registration is noticed at once, and any other failure once, after 15 awake minutes, fresh starts included.
//     A wait on origin posts no notice of its own, since the push summary reports it.
//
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
// The cut-off starts: a scheduling probe tick posts a line on each agent whose start was cut off, then ends its session.
// It looks in the dobby's own worktree and in that of each root-driven beam Deps.DrivenBeams lists.
//
// The action step:
//
//   - Only the dobby wired with Deps.Actions, the prime's, runs it.
//     Each tick settles the running action once its run has ended, ahead of the passes that may start what waited on it.
//     It then tells the orch once of each ended action, each forgotten draft,
//     and each released action that waits on a project removed before it landed.
//     A failed action or forgotten draft of an `operator_release` script also gets a user note, closed once it moves on.
//     Only an adopt hold and an anchor change stop both.
//   - A scheduling tick then starts the next ready action, one at a time in release order and at every autonomy level.
//     A pause of the hub, a replaced binary, an owed catch-up, a standing adopt hold, an anchor change,
//     an open front task of the prime and a failed settling each hold that start.
//     No cap on runs or accounts does.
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
//
// The hub events:
//
//   - Deps.RecordEvents takes the drafts of the dobby's acts and readings, and a nil one records nothing.
//     It returns the append's error, which only a batched event acts on.
//   - Dobby writes one for a run start, a landing it notices, a halt it reads, a chase, a run notice, a knock-off post,
//     a report mail, an intake conclusion, a triage line,
//     and a board squash or archive tag expiry attempt whose outcome changed, each at the site where the act is made.
//   - It leaves every draft's Actor empty, and Deps.RecordEvents names the dobby as actor.
//   - A halt is recorded once: RunState.HaltEvent keeps its key, so a restart writes nothing; What carries the settle stamp.
//   - The package records no event for the config rewrites of its carries and renames.
//
// The view:
//
//   - BuildView carries `beam.max_runs`, `beam.hub_max_runs` given the hub's slots, and each waiting task with its reason.
//     A task shows as starting while StartState.Starting records an unlisted first pass in flight and the dobby is alive.
//     When the hub's slots did not read, each task awaiting a turn waits on that.
//     A task starting ahead of its dependencies shows them with PlanAhead, ready or held on the plan-ahead bound.
//     It also carries kept pairs of cancelled runs and listed runs not done or cancelled, each with its landing-notice ask.
//   - The view does not read the task-limit hold, and the dobby log records it.
//
// Told-geometry tier: paths come from the caller; no lymcwd or CLI import, seam-tested.
package dobbyengine
