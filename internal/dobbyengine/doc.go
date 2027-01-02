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
// Where each topic stands: the sections below cover the loop, the hub events and the view.
// Each other topic has a doc file of its own:
//
//   - `passdoc.go`: the passes, the slot rule, parked and paused runs, plan-ahead starts and the action step.
//   - `catchupdoc.go`: the catch-up from origin.
//   - `chasedoc.go`: the run notices, the piecer, the nudge, the wait reminders, the knock-off posts and the stall chase.
//   - `landdoc.go`: the leftover pairs, the landing step, the landing notice, the per-task settings,
//     the description rewrite and the done-run clear.
//   - `reportdoc.go`: the batched report, the run watch, the gate-hold notice, the login keep,
//     the engine version, farm thread and held lock watches, and the cut-off starts.
//   - `upkeepdoc.go`: the board tidy, the friction reflection, the old agent reports, the build cache trim,
//     the camp keep, the board squash and the archive tag expiry.
//   - `triagedoc.go`: the intake, the triage, the triage agent and the sweep line.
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
