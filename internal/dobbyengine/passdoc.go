// passdoc.go holds the package documentation's sections on the passes and the starts:
// when a run gets a pass or a slot, when a task or an action starts, and what becomes of parked and paused runs.

// The passes:
//
//   - Each tick lists the runs whose parent worktree is this dobby's, from the prime's local batten status files.
//     It never reads the board for this, so a run whose task Land pruned is still driven through its teardown.
//   - A probe tick reads every run, and so does a tick that owes every run a full pass,
//     one after a tick that held its scheduling, failed to list, left out a run it had listed or listed one left alone,
//     and one after a change of `board.json`, the pause records, the hibernate request or the runs directory.
//     Any other tick reads again only the runs whose status files, batten's or the child's, changed or whose pass exited.
//     It keeps the last reading of each thing those runs cannot have touched, as keptreadings.go decides.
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
package dobbyengine
