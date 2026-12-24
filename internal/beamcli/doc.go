// Package beamcli is the beam module, whose verbs are:
//   - `lym beam create <slug>` makes a beam from a board project entry;
//   - `lym beam describe <slug>` records the change description the beam's orch wrote;
//   - `lym beam pr open <slug>`, `update`, `status` and `close` open, update, read and close its pull request;
//   - `lym beam ready <slug>` flags that a beam is ready to merge;
//   - `lym beam land <slug>` lands a beam into its parent;
//   - `lym beam merge-parent <slug>` files a task that merges a beam's parent branch into it;
//   - `lym beam start [slug] [--all]` brings up a beam's dobby and orch;
//   - `lym beam stop [slug] [--all]` brings them down, and with `--all` the whole hub on this machine;
//   - `lym beam root-drive <slug>` makes a self-driven beam root-driven again, the reverse of `lym adopt <slug>`;
//   - `lym beam status` shows every local dobby and orch;
//   - `lym beam autonomy` prints the worktree's `beam.autonomy` level and the resolved settlement table's action rows,
//     which say what each level lets the orch decide, so the orch reads its powers from the table at the level in force.
//     An overridden cell names its place, a refused override and an unread place are listed with their ways forward,
//     and the last column names what enforces each row;
//   - `lym beam chase-wait <slug> <stall-key> --until <time>` answers a `[dobby chase]` with a wait:
//     it records the wait in the state record of the nearest dobby above the run that chased that stall,
//     which keeps the stall quiet until the time;
//   - `lym beam triage-rules` prints the hub's copy of the one triage instruction the triage agent and the orch follow,
//     and runs from any worktree of the hub;
//   - the hidden `lym beam dobby` is the dobby process itself;
//   - the hidden `lym beam autonomy-set <level>`, which a click on the auto toggle of reed's bar runs,
//     sets the orch's `beam.autonomy` level to the one the click names.
//     It writes through `lym config beam --set` as a hand edit would.
//
// The verbs only call each owning module's function in-process, so no module learns another's state.
// The daemon's engine is `internal/dobbyengine`, and this package wires its seams over the hub.
// Every dobby is wired with the triage seams.
// They read the board's open notes, each with its board chain's autonomy level and triage settings.
// Each note also carries its issues, whether a run's agent filed it, and whether that run is still in flight.
// They also read the self-driven beam whose dobby each note falls to, its labels and the dobby's own level.
// A post sends one line to the dobby's own worktree's orch alone.
// A covered note is one whose type label `beam.triage_types` names and whose `beam.triage_cadence` is not `off`.
// At `full`, a bug or enhancement note is covered whatever the key names,
// and a feature note is not covered while the feature-note row keeps it for the operator.
// Nor is a research note the research-note row gives the orch.
// A note with a `triage_skip` reason is not covered.
// A recurring note, one carrying `recur`, is not listed.
// The post fails while that orch is not live and never walks up to an ancestor orch.
// The notes then stay fresh for a later tick.
// The triage seams also conclude the triage agent, which takes a line at `full` in place of the orch.
// The autonomy module starts it, running `lym board triage start` as a child in the dobby's worktree.
// The child runs under `<shortname>:AUTONOMY`.
// The triage seams read whether the agent's session took its line from its run record and its pane.
// Only the prime's dobby is wired with the issue intake, whose seams also read the hub repository's open issues.
// The module is hub-only, so it declares no `cliwire.Module`.
// Every verb but `start`, `stop` and `triage-rules` resolves its location through `battencli.ResolveBattenPrime`,
// so it runs from the hub's prime and from any beam, and acts on the prime's location.
//
// # create
//
// `create <slug>` takes an existing project entry that is not done.
// Its `beam` is false, or true with an owner that is this machine or none.
// Its parent must not read as owned by another machine.
// It first runs from the beam's parent worktree only: the prime, or the parent beam `boardengine.ParentBeam` names.
// It refuses, each naming its way forward:
//   - an absent entry, a note or a task;
//   - a done project;
//   - a beam another machine owns, naming `lym adopt <slug>`;
//   - a parent another machine owns, naming `lym adopt` of the nearest beam above it, else `root`;
//   - a run from any worktree but the parent's, naming that worktree and the same command there.
//
// The steps skip what is already there, so a re-run finishes a stopped create:
// the root claim, the beam's owner record, then the beam's batten run as a detached first pass that records the anchor.
// A new beam is root-driven: the owner record marks it so and records no owner,
// so it reads the owner of the worktree above it and moves with that worktree.
// The dobby and orch of the nearest self-driven worktree above it drive its tasks and ask its landing.
// That is the prime's at the top, and the beam runs no dobby or orch of its own.
// A project that is a beam already keeps its mark, so a beam made before the mark existed stays self-driven.
// `lym adopt <slug>` records an owner for a root-driven beam and makes it self-driven,
// and `lym beam root-drive <slug>` makes it root-driven again.
// `lym beam start` and `lym beam status` leave a root-driven beam out, and `lym beam start <slug>` refuses one.
// So the envelope of a root-driven beam names the adopt and then `lym beam start <slug>` as the way to its own orch.
// A run in flight is reported live and starts nothing.
// For a self-driven beam that is up with its orch down, the envelope then names `lym beam start <slug>`.
// Before it starts the run, it resolves the beam's Claude account afresh, dropping any row the slug's worktree left:
// a setting that resolves to no account this machine can run on refuses the create before the orch's first launch.
// A done run whose pair is gone is cleared by `battencli.ClearMotifRun` when its child ran the motif recipe;
// any other done run is refused, naming `lym batten cleanup --apply`.
// The verb makes, marks and pushes no pair itself: the run's Worktree-Create, Record-Write and Beam-Up do.
// A new beam starts with `beam.pull_request: off` in its own beam.yaml, whatever its parent has set.
// Beam-Up writes it once, so a value set on the beam later stays.
// `--anchor <dir>` is recorded in the run's seed on the first pass only, and a resume keeps it.
// Dobby never starts a beam project; only this verb or a hand pass starts or resumes its run.
// The beam flag is written first so a member started mid-create resumes into the beam instead of forking from the prime.
//
// # ready
//
// `ready <slug>` flags the beam ready to be merged into its parent, and the flag is final.
// It writes a `pawlengine.ReadyRecord` at `loomengine.BeamReadyPath` of the beam's pair.
// It then commits the landing directory.
// No verb removes the record; Finalize's landing, Beam-Down and the retired-row move end it.
// The flag does not say the project is finished.
// Once it stands and nothing works under the beam, the beam's dobby writes the land request itself.
// It runs anywhere in the hub and refuses what `land`'s entry check refuses.
// Flagged or not, it refuses a beam another machine owns, or whose parent another machine owns, naming `lym adopt`.
// For a beam not yet flagged it refuses, in order, each naming its way forward:
//  1. a run not at Beam-Await;
//  2. open members and child pairs;
//  3. a parent that holds changes the beam lacks, naming `lym beam merge-parent <slug>`;
//  4. a missing or invalid change description, naming `lym beam describe <slug>`;
//  5. a pull request GitHub's rules for the parent branch demand and none recorded, naming `lym beam pr open <slug>`;
//  6. a recorded pull request that is closed, open at another head, unmergeable or merged without every beam commit.
//
// A parent commit that changes nothing in the beam, such as the beam's own squash commit, passes the third check.
// So does any parent once the beam's recorded pull request is merged into it with every beam commit.
//
// A beam whose `beam.pull_request` is `trail` passes with none recorded, since Finalize opens its own.
// That value is found by the per-task lookup up the board's project chain from the beam, as for any run.
// A beam with no commits beyond its parent also passes, since Finalize lands it with no pull request.
//
// Under `review`, the verb first brings the beam's pull request to the beam's head.
// It does so before it checks the pull request conditions.
// With none recorded it opens one through the `pr open` sequence.
// A recorded one whose pushed head is not the beam's head is brought up to it through the `pr update` sequence.
// A beam with no commits beyond its parent gets none, as a task does.
// So does a beam whose origin lacks a fact a pull request needs.
// A recorded pull request GitHub reports blocked then passes, since the approval it owes is what the landing waits for.
// The beam's dobby holds the landing while its recorded pull request is neither merged nor approved at the beam's head.
// It posts one notice naming the pull request and `lym beam land <slug>`, which ends the wait on the operator's word.
// Under `trail` and `off` the dobby asks for the landing as soon as nothing works under the beam.
// The record names its beam because a pair forked from the beam inherits the beam's `_lym` records.
// The beam's orch or the operator runs it.
//
// A beam whose recorded pull request GitHub merged into its parent branch with every beam commit needs no `ready`.
// The dobby that lands the beam reads that state about once a minute.
// Once nothing works under the beam, it flags the beam through the same sequence and writes the land request.
// A refusal of that sequence is posted once as a landing the dobby could not ask for.
// A pull request merged without a beam commit, or into another branch, leaves the beam to its orch.
//
// # describe
//
// `describe <slug>` records the beam's change description and returns its path.
// The beam's orch writes the description, `summary.md` in the beam's landing directory.
// Under a recorded pull request the beam's dobby also rewrites it after each member landing:
// its describer agent writes a draft, and the same sequence records the draft in place of the description.
// A refused draft leaves the recorded description standing.
// It runs anywhere in the hub and refuses what `land`'s entry check refuses.
// It refuses a beam another machine owns, or whose parent another machine owns, naming `lym adopt`.
// It refuses a beam with no pawl run, a run not at Beam-Await, and a beam whose ready record stands.
// A run at Beam-Await passes in every state, so a halted run is served.
// A refused description stamps nothing, since validation precedes the commit.
// With a pull request recorded, `describe` then runs the `pr update` sequence so the pull request carries the text.
//
// `describe <slug> --draft` records nothing and writes a starting point at `summary.md`.
// It refuses when `summary.md` already stands, so an edited or recorded description is never overwritten.
// The draft ends with a Merge danger section whose placeholders the orch must replace before recording succeeds.
//
// # pr
//
// `pr open <slug>` and `pr update <slug>` are thin verbs over `internal/pullrequest`.
// They act only on the pull request from the beam's own branch into its parent.
// They open, edit and reopen it, never merge, and change nothing once the ready record stands.
// They read a token only through `internal/githubclient`.
// Each refuses, naming the way forward:
//   - an entry that is not an open beam with a pair here;
//   - an owner of another machine;
//   - a run not at Beam-Await;
//   - a stood ready record.
//
// `open` refuses:
//   - a beam with no change description;
//   - a beam with no commit beyond its parent;
//   - an origin that `landingshed.OriginMissing` finds a fact missing from;
//   - a beam GitHub could not merge as it stands: one with a merge task not done, or one whose head conflicts.
//
// A beam only behind its parent opens, since GitHub merges it.
// A recorded pull request that GitHub reports open answers `already`, and a closed one is reopened.
// A merged one changes nothing.
// The beam's dobby lands a beam whose pull request is merged into its parent branch with every beam commit.
// With none recorded it pushes the beam branch and finds or creates the pull request from the description.
// It then records `Number`, `URL` and `PushedHead`.
// A record write that fails after a pull request stands is refused, and a re-run of `open` records it.
//
// `update` refuses a beam with no pull request recorded.
// Otherwise it pushes the branch and sets the title and body from the description.
// `open` and `update` refuse while the beam carries a landing commit its parent push has not settled.
//
// `status <slug>` is read-only and answers at any row up to Beam-Down.
//
// `close <slug>` refuses a beam with no pull request recorded.
// It closes an open recorded pull request with one comment and drops it from the landing record.
// A pull request GitHub reports closed or merged is only dropped.
// The orch closes a pull request only to land without one, never to add work.
//
// # land
//
// `land <slug>` asks the beam's pawl run to land the beam by writing a land request, and starts no run of its own.
// It runs anywhere in the hub, a task pair and the beam itself included.
// It resolves the prime from the cwd's worktree.
// It never uses `battencli.ResolveBattenPrime`, which refuses a worktree that is neither the prime nor a beam.
// The request is a `pawlengine.LandRequest` that Beam-Await consumes.
// The beam's pair is removed only at the run's teardown.
// It reads no review: under `beam.pull_request` `review` it ends the dobby's wait for the operator's approval,
// so it runs only on the operator's word.
//
// It refuses, in order, each naming its way forward:
//   - an entry that is not an open beam project of this machine with a pair that carries the mark;
//   - a beam with no pawl run;
//   - a beam whose run is not running at Beam-Await;
//   - a beam this machine does not own, or whose parent another machine owns;
//   - a beam whose ready record does not flag it;
//   - `battencli.BeamLandRefusal`.
//
// The request is only a file.
// Beam-Await accepts only a request naming its own run.
// It writes the landing hold first, stops the dobby.
// It then re-runs every check above but the run-at-Beam-Await one before anything lands.
//
// `BeamLandRefusal` judges members and member pairs alone:
// any open entry whose `hubgeom.ParentOf` is the beam, through any depth of grouping projects,
// and any local pair whose origin record names the beam as its parent worktree.
// The beam's orch is no blocker, since it runs until Beam-Down.
//
// Batten's start guard applies the same refusal to a project entry, and Worktree-Create applies it again after its claim.
// The guard also refuses a run of a grouping project or of a beam with no local pair.
// A landing forks no pair, and Worktree-Create never calls `Add` for a project.
//
// Bound: a pair on another machine whose origin names the beam is not seen when its entry does not name the beam.
//
// # merge-parent
//
// `merge-parent <slug>` files the beam's merge task, a released darn task in the beam's project.
// Its run merges the beam's parent branch into the task's branch, and the task's landing brings that into the beam.
// It runs anywhere in the hub and refuses what `land`'s entry check refuses.
// It refuses a beam another machine owns, or whose parent another machine owns, naming `lym adopt`.
// It refuses a beam with no pawl run, a run not at Beam-Await, and a beam whose ready record stands:
// a member filed after the flag never starts, and its open entry would hold the beam's landing.
// It refuses a beam whose origin record names no parent branch, naming `lym fabric reconcile`,
// and a beam that holds an open merge task.
// A merge task is found by its project and its slug's `-merge-in` suffix.
// The new one takes the first such slug that no board entry, batten run directory or task branch holds.
// Only a beam whose merge with the parent stops on a conflict gets a task with the Code-Review perch on.
// Any other gets one whose run settings turn the perch off, since the beam's own pull request reviews the merge again.
// That includes a beam only behind its parent.
// The per-task lookup reads its `beam.pull_request` as `merge-in`, so it lands with no pull request by a true merge.
// No layer and no run_settings may set `merge-in`: the lookup answers it for a beam's merge task alone.
// The beam's dobby starts it as any member.
// The orch runs it before `ready`, which refuses while the parent holds changes the beam lacks.
// Finalize brings the parent in again at the landing.
//
// # start
//
// `start [slug] [--all]` brings a beam up through `orchcli.BeamUp`: its dobby, its runs strand and its orch.
// No slug names the acting worktree's beam, the prime or a marked beam pair.
// The slug `root` names the prime, and any other slug names that beam from anywhere in the hub.
// A task pair, a worktree whose origin record carries no beam mark and a slug with no local beam pair are refused.
// The verb does not resolve through `battencli.ResolveBattenPrime`.
// That would make these refusals and `BeamUp`'s hold refusal unreachable.
// A slug and `--all` together are refused.
//
// `hubreconcile.Ensure` runs once over the first target.
// `--all` names the prime and every local self-driven beam this machine owns.
// A beam that fails to come up records its error on its entry, the others still start, and the verb exits non-zero.
// Every `BeamUp` refusal applies to the beam it acts on.
// Among them are an owner of another machine and a hold of a run other than the beam's own landing.
// A beam held by its own pawl run's landing gets its orch back, and its dobby stays down.
// The verb is idempotent.
//
// # stop
//
// `stop [slug]` resolves its target as `start` does and calls `orchcli.BeamDown`.
// `BeamDown` ends the beam's orch, its dobby and the orch session's provider process.
// The run loops below the dobby end with it, and the beam's next dobby resumes their runs, as after a pause.
// Only a cancel or a hand-over to another machine leaves a run halted for its parent.
//
// `stop --all` takes the hub down on this machine, every worktree whoever owns it, and writes no tracked record.
// A slug beside `--all` is refused.
// The caller's process re-starts the verb detached through `selfexec`,
// so the end of the session it ran from does not cut it.
// The detached process goes past every failed step and names each in its report, which goes to lym's log.
// A hub pause entry already standing covers the stop and stays.
// It writes no pause intent, and a Bolt hold stays as it stands.
// Bound: the stop ends agent steps mid-step; a run's transitions are pushed or owed,
// so the cut step runs again once `lym beam start --all` or `lym s` brings the hub back.
// A stop that dies midway leaves its pause entry, which `lym tender resume` lifts.
//
// # root-drive
//
// `root-drive <slug>` resolves its target as `stop` does and refuses the prime.
// Before anything stops, it refuses an entry the board does not hold as an open beam.
// It refuses a beam that is root-driven already and a beam another machine owns.
// It refuses a beam whose worktree above another machine owns, since a root-driven beam moves with that worktree.
// It refuses a run from inside the beam's own orch pane, since the stop ends that pane before the board write.
// It then calls `orchcli.BeamDown` and makes the owner write only once the beam's orch and dobby are down.
// The write clears the beam's owner and sets its root-driven mark.
// So the beam's own dobby never drives its runs beside the dobby above it.
// The dobby and orch of the nearest self-driven worktree above then drive the beam's tasks, runs and landing.
// They read the board's mark at their next tick, so a run in flight goes on and nothing restarts.
// A failed stop leaves the beam self-driven, and the refusal names `lym beam start <slug>`.
//
// # status
//
// `status` prints, once, the dobby section a beam's window draws.
// It does so for the prime and each local beam `hubgeom.DobbyStart` lists.
// The section shows whether the dobby is alive with its `beam.max_runs` and `beam.hub_max_runs`.
// Each run it drives shows its state, stage, time in the stage, last pass and whether it owes a landing notice.
// A run at the implementer row shows how many batches are done and left.
// It then shows each batch's state, time, card count and cards.
// Its token cell is unknown, since no transcripts are read.
// Each released task the dobby has not started shows what it waits on.
// That can be its open dependencies, unless it may start ahead of them.
// It can also be another machine's ownership, a pause, a start batten refuses, or a refused start and its retry.
// It may also wait on `beam.max_runs`, or on runs ahead of their dependencies at that cap or `beam.hub_max_runs`.
// A ready task shows its last refused start when one is recorded.
// A task starting ahead of its dependencies shows them on its ready line.
// Each entry also carries the beam's orch:
// whether its strand and its watcher are live, and the session id it recorded.
// A live dobby's runs are drawn from the listing record it saved, any other dobby's built from the run files;
// each view's `runs_from` says which, `runs_listed_at` when the record was written, and a Debug line its age.
// A record that carries no write time gives neither that time nor an age.
// `--build-listing` builds every dobby's listing from the run files, the read to time or debug the listing by.
// Under `accounts` it carries the accounts block the window draws for the Claude accounts registered on this machine.
// While the hub sets `claude.account_letters`, the block holds only the accounts those letters map to.
// It shows each account by its letters and number, such as A, B [1], on its first line,
// with a line per usage window giving its use, reading age, forecast and time to its reset.
// A window the account's plan lacks is named absent, a reading older than its window is marked stale,
// and an active usage limit's block and the account a fresh auto session takes are shown.
// The envelope also carries `adopt_checks` and `adopt`, each absent when the hub holds no such record.
// An `adopt_checks` item holds the subject, its state, the tier in flight and the tiers done,
// and the paths of its log and output.
// `adopt` holds the hold's kind, machine, time and subjects,
// under an adopt-fix hold the fix task and each subject's tries, and for this machine's own hold the way forward.
// `machine_refused` holds the refusal that keeps every dobby of this machine from starting.
// That happens when no directory holds this machine's file.
// It names the variable to set and the restart, and is absent when the directory resolves.
// A view that does not read carries its error in its entry, the others still read, and the verb fails naming each.
// It starts nothing.
// It writes only the empty orch directory its watcher probe creates, and what reading the accounts writes:
// the account registry's one-time seed and a usage record's one-time take of the hubs' reading.
//
// # dobby
//
// `dobby <worktree root>` is hidden and internal; `dobbyengine.SpawnDetached` launches it.
// It reaps every child it already has through `proc.ReapInheritedChildren`.
// A dobby re-exec'd onto a new binary keeps the batten passes its old image started.
// It runs `dobbyengine.Run` over `hubDobbyDeps` under a SIGINT/SIGTERM context.
// It registers its `runproc` record only once `Run` holds the lock,
// so the pair teardown of a landed beam can end that beam's dobby.
// Once it holds the lock it moves into the scope `dobbyengine.ScopeUnit` names for its pid.
// The scope is capped at `beam.dobby_memory_max_mib`, so the dobby never counts against its starting pane's cap.
// That holds whether `lym beam start` ran in the orch's pane or in a host shell.
// A dobby a test binary runs stays where it is.
// It prints `already_running` when the lock stays held past the lock wait.
//
// Its gate-hold notices, run notices and watch lines carry the run's beam.autonomy level, read as each is built.
// A run whose value is refused is stamped off, and the dobby posts the refusal to its orch once per episode.
// The dobby also reads the level of each run whenever it lists its runs,
// so a run it sends no mail about still has its refusal posted.
//
// A path that is neither the prime nor a local pair whose origin record carries the beam mark is refused.
// The refusal names `lym beam start` and comes before anything is registered or locked.
// A hand invocation therefore can do no more than `lym beam start` does.
//
// A fresh dobby is unregistered from its spawn until it holds its lock.
// A beam dobby spawned inside a teardown of its own beam escapes that teardown; the worktree-gone exit ends it.
// Bound: `runproc.End` of the beam's own slug also ends its dobby, as a cancel of the beam's landing run does.
// `lym beam start` brings it back if the beam stays.
//
// # The dobby's seams
//
// `hubDobbyDeps` fills every seam of the engine from told paths.
// The dobby's working directory is the hub root and never a worktree.
// Only the prime's dobby carries the hub's hibernate request and Slack relay.
// It alone also trims the build cache of the scoper the hub's gate config names.
// It alone keeps the hub's account logins through the account keeper:
// it tells the orch of an account near its re-login.
// Its `Tick` alone also starts a read of where the hub's terminal windows stand, at most every few minutes.
// The read records a window moved by hand into a tile of another desktop as homed there.
// It also restarts the hub's pushers at the start of its `Tick`, the one hub-wide pusher restart:
// the prime's, the board's, the landing target's and that of each beam pair with parent work.
// A parent target whose push is refused is settled instead.
// Every dobby hosts the pushers it starts, its passes' included, each on a goroutine of its own process,
// so it spawns no `lym loom pusher` process; a test binary's dobby hosts none.
// Every dobby's `Deps.RecordEvents` appends its events to the hub's event record through `boardengine.RecordEvents`.
// Each event names the dobby as its actor.
// Every dobby also runs the run relay of `internal/relayengine`, which `dobbyRelay` builds once.
// The relay signs as `<shortname>:RELAY` for the prime's dobby and `<shortname>:<slug>:RELAY` for a beam's.
// The wiring hands it each line the dobby would post to the orch, in place of the post:
// the run notice, chase, gate-hold, run-watch, report, notice, triage, intake and failed-action lines.
// It also gives the relay a creel client signed as the dobby's autonomy module,
// so the relay takes over what an older build's module left, and the module's cache to hand its draft offers to.
// Every dobby builds the autonomy module of `internal/autonomyengine` too, in `dobbyAutonomyModule`.
// The module mails as `<shortname>:AUTONOMY` or `<shortname>:<slug>:AUTONOMY`.
// It runs its lym verbs as children under the unscoped `<shortname>:AUTONOMY`.
// Every dobby's `Deps.Module` runs the module's timers.
// While the module runs, it also hands the module the triage, sweep, triage conclusion, intake conclusion and tidy lines.
// Every dobby's `Deps.Tick` runs the relay's `Tick`.
// The prime's joins it with its other work, and a beam's runs it alone.
// A tick that fails is logged once per episode and fails no tick of the dobby.
// Only a beam's dobby is given the landing step, the start hold and the member flagging.
// Bound: a teardown in flight when the dobby stops ends half done;
// the next attempt or `lym cleanup --apply` finishes it.
// Bound: `Deps.Tick` runs after the tick's other steps.
// So while a tick fails before it, no pending request is taken up and no relay is started.
package beamcli
