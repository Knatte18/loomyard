// Package beamcli is the beam module, whose verbs are:
//   - `lym beam create <slug>` makes a beam from a board project entry;
//   - `lym beam start-goal <slug>` makes a project with an approved goal ready to run by itself;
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
//     which say what each level lets the orch decide.
//     It says whether the level is the worktree's own or inherited, and from where.
//     An overridden cell names its place, a refused override and an unread place are listed with their ways forward,
//     and the last column names what enforces each row;
//   - `lym beam chase-wait <slug> <stall-key> --until <time>` answers a `[dobby chase]` with a wait:
//     it records the wait with the nearest dobby above the run that chased that stall,
//     which keeps the stall quiet until the time;
//   - `lym beam triage-rules` prints the hub's copy of the one triage instruction the triage agent and the orch follow,
//     and runs from any worktree of the hub;
//   - the hidden `lym beam dobby` is the dobby process itself;
//   - the hidden `lym beam autonomy-set <level>` sets the orch's `beam.autonomy` level to the one given,
//     as a hand edit through `lym config beam --set` would, or with `inherit` removes a beam's own level.
//
// Every dobby posts the board's covered open notes for triage, one line per post, to its own worktree's orch alone.
// While that orch is not live, the notes stay fresh for later.
// Each open note falls to the dobby of one self-driven beam.
// A covered note is one whose type label `beam.triage_types` names and whose `beam.triage_cadence` is not `off`.
// With auto on, a bug or enhancement note is covered whatever the key names,
// and a feature note is covered under an approved goal and not covered while the feature-note row reads operator for it.
// Nor is a research note the research-note row gives the orch.
// A note with a `triage_skip` reason is not covered.
// A recurring note, one carrying `recur`, is not listed.
// With auto on, the triage agent takes a line in place of the orch.
// Only the prime's dobby takes in the hub repository's open issues.
// The module is hub-only.
// Every verb but `start`, `stop` and `triage-rules` runs from the hub's prime and from any beam,
// and acts on the prime's location.
//
// # create
//
// `create <slug>` takes an existing project entry that is not done.
// Its `beam` is false, or true with an owner that is this machine or none.
// Its parent must not read as owned by another machine.
// It first runs from the beam's parent worktree only: the prime, or the parent beam.
//
// It claims the root, writes the beam's owner record and starts the beam's batten run as a detached first pass,
// which records the anchor.
// A re-run finishes a stopped create.
// A new beam is root-driven: the owner record marks it so and records no owner,
// so it reads the owner of the worktree above it and moves with that worktree.
// The dobby and orch of the nearest self-driven worktree above it drive its tasks and ask its landing.
// That is the prime's at the top, and the beam runs no dobby or orch of its own.
// A project that is a beam already keeps its mark, so a beam without the mark stays self-driven.
// `lym adopt <slug>` records an owner for a root-driven beam and makes it self-driven,
// and `lym beam root-drive <slug>` makes it root-driven again.
// `lym beam start` and `lym beam status` leave a root-driven beam out.
// So the envelope of a root-driven beam names the adopt and then `lym beam start <slug>` as the way to its own orch.
// A run in flight is reported live and starts nothing.
// For a self-driven beam that is up with its orch down, the envelope then names `lym beam start <slug>`.
// The beam's Claude account is resolved afresh, whatever the slug's worktree left behind.
// A done run of the motif recipe whose pair is gone is cleared.
// The verb makes, marks and pushes no pair itself: the run does.
// A new beam starts with `beam.pull_request: off` in its own beam.yaml, whatever its parent has set.
// It starts with no `beam.autonomy` of its own, so it inherits the level above it.
// A self-driven beam under an approved goal is the exception: it starts with auto and away of the approved level.
// Both are written once, so a value set on the beam later stays.
// `--anchor <dir>` is recorded in the run's seed on the first pass only, and a resume keeps it.
// Dobby never starts a beam project; only this verb, `start-goal` or a hand pass starts or resumes its run.
//
// # start-goal
//
// `start-goal <slug>` takes the steps of `create` for a project whose goal the operator has approved.
// It refuses a project with no approval, with a reached goal, or with a budget that has reached a limit.
// A dev build refuses it in a hub that is not its sandbox.
// The beam is self-driven and owned by this machine, and a root-driven beam becomes so.
// When the beam's run brings the beam up, it sets auto and away of the approved level on that beam alone.
// It then starts the beam's dobby and orch.
// For a beam that is up already, the verb sets the two values and brings the two up itself.
// The beam's dobby turns auto and away off once when the goal or a limit of the budget is reached,
// or the approval is withdrawn.
// From a lym session it refuses a beam whose own auto or away is another than the approved level has.
// It refuses one too that inherits another value after the level was set on it,
// so no agent undoes a choice of the operator.
// The verb flags nothing ready: the beam lands only on the operator's word.
//
// # ready
//
// `ready <slug>` flags the beam ready to be merged into its parent, and the flag is final.
// The flag is a committed ready record in the beam's landing directory.
// No verb removes the record; the beam's landing, its teardown and the retired-row move end it.
// The flag does not say the project is finished.
// Once it stands and nothing works under the beam, the beam's dobby writes the land request itself.
// It runs anywhere in the hub.
//
// Under `trail`, the landing opens the beam's pull request itself.
// The `beam.pull_request` value is looked up the board's project chain from the beam, as for any run.
// A beam with no commits beyond its parent lands with no pull request.
//
// Under `review`, the verb opens the beam's pull request, or brings a recorded one up to the beam's head.
// A beam with no commits beyond its parent gets none, as a task does.
// So does a beam whose origin lacks a fact a pull request needs.
// A recorded pull request GitHub reports blocked does not hold the flag,
// since the approval it owes is what the landing waits for.
// The beam's dobby holds the landing while its recorded pull request is neither merged nor approved at the beam's head.
// It posts one notice naming the pull request and `lym beam land <slug>`, which ends the wait on the operator's word.
// Under `trail` and `off` the dobby asks for the landing as soon as nothing works under the beam.
// The record names its beam because a pair forked from the beam inherits the beam's `_lym` records.
//
// A beam whose recorded pull request GitHub merged into its parent branch with every beam commit needs no `ready`.
// Once nothing works under the beam, its dobby flags it and writes the land request.
// A pull request merged without a beam commit, or into another branch, leaves the beam to its orch.
//
// # describe
//
// `describe <slug>` records the beam's change description, `summary.md` in the beam's landing directory,
// and returns its path.
// Under a recorded pull request the beam's dobby also rewrites and records it after each member landing.
// A refused draft leaves the recorded description standing.
// It runs anywhere in the hub.
// A run at Beam-Await passes in every state, so a halted run is served.
// With a pull request recorded, the pull request then takes the new text.
//
// `describe <slug> --draft` records nothing and writes a starting point at `summary.md`.
// An edited or recorded description is never overwritten.
// The draft ends with a Merge danger section whose placeholders the orch must replace before recording succeeds.
//
// # pr
//
// `pr open <slug>` and `pr update <slug>` act only on the pull request from the beam's own branch into its parent.
// They open, edit and reopen it, never merge, and change nothing once the ready record stands.
//
// A beam only behind its parent opens, since GitHub merges it.
// A recorded pull request that GitHub reports open answers `already`, and a closed one is reopened.
// A merged one changes nothing.
// With none recorded, `open` pushes the beam branch and finds or creates the pull request from the description.
// It then records `Number`, `URL` and `PushedHead`.
// A re-run of `open` records a pull request that stands unrecorded.
//
// `update` pushes the branch and sets the title and body from the description.
//
// `status <slug>` is read-only and answers at any row up to Beam-Down.
//
// `close <slug>` closes an open recorded pull request with one comment and drops it from the landing record.
// A pull request GitHub reports closed or merged is only dropped.
// Close a pull request only to land without one, never to add work.
//
// # land
//
// `land <slug>` asks the beam's pawl run to land the beam by writing a land request, and starts no run of its own.
// It runs anywhere in the hub, a task pair and the beam itself included.
// The beam's pair is removed only at the run's teardown.
// It reads no review: under `beam.pull_request` `review` it ends the dobby's wait for the operator's approval,
// so it runs only on the operator's word.
// The beam's orch is no blocker, since it runs until Beam-Down.
//
// Bound: `land` does not see a pair on another machine whose origin names the beam
// when its entry does not name the beam.
//
// # merge-parent
//
// `merge-parent <slug>` files the beam's merge task, a released darn task in the beam's project.
// Its run merges the beam's parent branch into the task's branch, and the task's landing brings that into the beam.
// It runs anywhere in the hub.
// A member filed after the ready flag never starts, and its open entry would hold the beam's landing.
// A merge task's slug ends in `-merge-in`.
// Only a beam whose merge with the parent stops on a conflict gets a task with the Code-Review perch on.
// Any other gets one whose run settings turn the perch off, since the beam's own pull request reviews the merge again.
// That includes a beam only behind its parent.
// Its `beam.pull_request` reads as `merge-in`, so it lands with no pull request by a true merge.
// No layer and no run_settings may set `merge-in`: it is for a beam's merge task alone.
// The beam's dobby starts it as any member.
// The task goes before `ready`.
// The landing brings the parent in again.
//
// # start
//
// `start [slug] [--all]` brings up a beam's dobby, its runs strand and its orch.
// No slug names the acting worktree's beam, the prime or a marked beam pair.
// The slug `root` names the prime, and any other slug names that beam from anywhere in the hub.
//
// `--all` names the prime and every local self-driven beam this machine owns.
// A beam that fails to come up records its error on its entry, the others still start, and the verb exits non-zero.
// A beam held by its own pawl run's landing gets its orch back, and its dobby stays down.
// The verb is idempotent.
// A dev build refuses it in a hub that is not its sandbox, before it writes anything.
// It refuses while a stop of the hub or of the beam is under way.
//
// # stop
//
// `stop [slug]` takes its target as `start` does
// and ends the beam's orch, its dobby and the orch session's provider process.
// The run loops below the dobby end with it, and the beam's next dobby resumes their runs, as after a pause.
// Only a cancel or a hand-over to another machine leaves a run halted for its parent.
// It refuses while another stop of the same beam is under way.
//
// `stop --all` takes the hub down on this machine, every worktree whoever owns it, and writes no tracked record.
// It runs detached, so the end of the session it ran from does not cut it.
// It goes past every failed step and names each in its report, which goes to lym's log.
// It shows on every terminal attached to the hub that it has begun and what it waits for.
// It holds the hub's stop lock while it runs, under which no orch or dobby of the hub is started.
// An orch the operator closes meanwhile therefore stays down, and a second `stop --all` only says that one is under way.
// The lock goes with the process, so a stop that dies holds back no start.
// Once every session is down it ends the processes that serve the whole hub:
// the Slack relay, the detached pushers, the creel daemon and last the gate farm's listener.
// Each comes back with the next start or the next verb that needs it, and a push cut off stays owed.
// Bound: the script of a running action is left running, since one cut short leaves its work half done.
// The report names the action as a failed step, and `lym action stop <slug>` ends it.
// Bound: a gate call run outside the hub's sessions is not ended.
// Neither is a detached gate runner started from the prime or a plain worktree of the hub's repository.
// Such a runner has no pair to be registered under;
// it ends by itself once its lease has passed.
// When a gate call still uses the listener after `farmIdleWait`, the listener stays and the report names it.
// Another's hub pause entry already standing covers the stop and stays.
// The stop's own stays too once someone asks for a hub pause while it runs.
// It writes no pause intent, and a Bolt hold stays as it stands.
// Bound: the stop ends agent steps mid-step; a run's transitions are pushed or owed,
// so the next dobby runs the cut step again once `lym beam start --all` or `lym s` brings the hub back.
// A run that a pause or a hold of its own covers waits until that is lifted.
// A stop that dies midway leaves its pause entry, which the next `stop --all` or `lym tender resume` lifts.
//
// # root-drive
//
// `root-drive <slug>` takes its target as `stop` does.
// It ends the beam's orch and dobby, and only once both are down clears the beam's owner and sets its root-driven mark.
// So the beam's own dobby never drives its runs beside the dobby above it.
// The dobby and orch of the nearest self-driven worktree above then drive the beam's tasks, runs and landing.
// A run in flight goes on and nothing restarts.
//
// # status
//
// `status` prints, once, the dobby section a beam's window draws.
// It does so for the prime and each local beam that takes a dobby.
// The section shows whether the dobby is alive with its `beam.max_runs` and `beam.hub_max_runs`.
// Each run it drives shows its state, stage, time in the stage, last pass and whether it owes a landing notice.
// A run at the implementer row shows how many batches are done and left.
// It then shows each batch's state, time, card count and cards.
// Its token cell is unknown, since no transcripts are read.
// Each released task the dobby has not started shows what it waits on.
// A task the dobby is starting shows as starting until its run is listed.
// What a task waits on can be its open dependencies, unless it may start ahead of them.
// It can also be another machine's ownership, a pause or a reached budget of an approved goal above it.
// A start batten refuses, or a refused start and its retry, shows too, as does any other backoff before a start.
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
// `long_held_locks` holds each of the hub's briefly meant locks that a live process has held for 10 minutes.
// An item names the lock, its holder, since when it is held, and the processes blocked on it.
// The section is absent when there is none.
// The time the machine slept does not count, as far as the prime's dobby saw it sleep.
// The section cannot show the lock of a record `status` itself reads, such as a dobby's state record or the board file.
// A hold of such a lock holds `status` too.
// `machine_refused` holds the refusal that keeps every dobby of this machine from starting.
// That happens when no directory holds this machine's file.
// It names the variable to set and the restart, and is absent when the directory resolves.
// A view that does not read carries its error in its entry, the others still read, and the verb fails naming each.
// It starts nothing.
// It writes only an empty orch directory, and what reading the accounts writes:
// the account registry's one-time seed.
//
// # dobby
//
// `dobby <worktree root>` is hidden and internal.
// A dobby re-exec'd onto a new binary keeps the batten passes its old image started.
// It runs until SIGINT or SIGTERM.
// The pair teardown of a landed beam ends that beam's dobby.
// It runs in its own scope, capped at `beam.dobby_memory_max_mib`,
// so it never counts against its starting pane's cap.
// That holds whether `lym beam start` ran in the orch's pane or in a host shell.
// A dobby a test binary runs stays where it is.
// It prints `already_running` when the lock stays held past the lock wait.
//
// Its gate-hold notices, run notices and watch lines carry the run's current beam.autonomy level.
// A run whose value is refused is stamped off, and the dobby posts the refusal to its orch once per episode,
// also for a run it sends no mail about.
//
// A hand invocation can do no more than `lym beam start` does.
//
// A fresh dobby is unregistered from its spawn until it holds its lock.
// A beam dobby spawned inside a teardown of its own beam escapes that teardown; the worktree-gone exit ends it.
// Bound: ending the runs of the beam's own slug also ends its dobby, as a cancel of the beam's landing run does.
// `lym beam start` brings it back if the beam stays.
//
// # What each dobby does
//
// The dobby's working directory is the hub root and never a worktree.
// Every dobby looks on each tick whether the hub's creel daemon answers, and starts it when it does not;
// after five starts in a row that no answer followed, it starts none until the daemon answers again.
// Only the prime's dobby carries the hub's hibernate request and Slack relay.
// It alone keeps the hub's tent camp up while a switch of the `tent` module is on.
// It alone also trims the build cache of each language the hub's gate config lists.
// It alone keeps the hub's account logins:
// it tells the orch of an account near its re-login.
// It alone tells the orch when the hub's sessions move onto another version of Claude Code or Codex.
// It alone tells its orch, once, of each lock `status` lists under `long_held_locks`, and it ends no holder.
// It alone also reads where the hub's terminal windows stand, at most every few minutes.
// A window moved by hand into a tile of another desktop is recorded as homed there.
// A window that its full home passed on is taken back there once a tile is free.
// It also makes the one hub-wide pusher restart:
// the prime's, the board's, the landing target's and that of each beam pair with parent work.
// A parent target whose push is refused is settled instead.
// Every dobby hosts the pushers it starts, its passes' included, in its own process,
// so it spawns no `lym loom pusher` process; a test binary's dobby hosts none.
// Every dobby's events go to the hub's event record, each naming the dobby as its actor.
// Every dobby also runs a run relay,
// which signs as `<shortname>:RELAY` for the prime's dobby and `<shortname>:<slug>:RELAY` for a beam's.
// The relay takes each line the dobby would post to the orch, in place of the post:
// the run notice, chase, gate-hold, run-watch, report, notice, triage, intake and failed-action lines.
// Every dobby has an autonomy module too.
// The module mails as `<shortname>:AUTONOMY` or `<shortname>:<slug>:AUTONOMY`.
// It runs its lym verbs as children under the unscoped `<shortname>:AUTONOMY`.
// While the module runs, it also takes the triage, sweep, triage conclusion, intake conclusion and tidy lines.
// Only a beam's dobby has the landing step, the start hold and the member flagging.
// Bound: a teardown in flight when the dobby stops ends half done;
// the next attempt or `lym cleanup --apply` finishes it.
// Bound: while a tick fails in its earlier steps, no pending request is taken up and no relay is started.
package beamcli
