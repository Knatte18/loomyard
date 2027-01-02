// Package pairteardown is the one sequence that ends a pair.
// It waits for the pair's loom driver to go quiet and probes for removal refusals.
// It then kills the pair's step loop, ends the pair's reed session, and removes the pair.
// Teardown.Run runs the whole sequence, and Teardown.EndSession and Teardown.RemovePair are its two phases.
// The package also reads the inputs a run's state is derived from, and reads and clears a run's park mark.
//
// The sequence has its own package because fabric cannot end a session itself without an import cycle.
// The package sits outside the Fabric Vocabulary owner set,
// so it says "pair" and "task worktree" and passes fabriclayout.RemoveResult through whole.
//
// # Sequence
//
// EndSession waits for the pair's driver to go quiet, bounded by Request.QuietWait.
// With the task worktree present, a pair with nothing left to do skips the wait and every driver check.
// Nothing left to do is an ended or owned_elsewhere Request.Verdict,
// a live pause entry covering the slug, a local board entry that reads done,
// a Finalize Done in the status history with no live registered batten
// (batten still runs Land and deploy after Finalize Done),
// or, with Request.QuietAtQuestion, agents that are idle at a question.
// A skipped pair's run lock still counts.
// A holder waiting at the network gate passes at once,
// and so does a step waiting on an agent that a pause interrupted,
// or, with Request.QuietAtQuestion, on one idle at a question,
// so such a run is removed with no wait.
// Any other holder is waited for, for a bounded time.
// One that remains is refused with ErrDriverBusy and nothing ended.
// `--force` answers dirtiness only, never the wait.
// RemoveQuietWait is the quiet wait of `fabric remove`, which also takes RefuseWhenBusy and QuietAtQuestion.
//
// A refusal of the removal is returned by EndSession unchanged and ends no session, strand or registered process.
// Otherwise EndSession ends every process registered under the pair's slug and the processes below them,
// for a present or a gone task worktree.
// It spares the calling process and its ancestors, the orch's provider process and a teardown child.
// Survivors, or a driver lock still held, are an ErrDriverBusy refusal with Request.RefuseWhenBusy
// and no loop end or session end after it.
// Without RefuseWhenBusy they are set on SessionResult.Survivors and SessionResult.DriverWasLive,
// and the teardown goes on.
// The pair's drift capture job is terminated.
// With the task worktree present, the pair's step loop and its in-flight step tree are killed,
// and the loop's teardown mark bars every later loop up to the removal.
// The session ends only after the in-flight step is dead.
// With the task worktree gone, no path under it is recreated.
//
// RemovePair archives the pair's logs and removes the pair.
// A refusal raised only by the removal itself means the pair changed after EndSession; the session is already ended.
// Request.ClearStray makes RemovePair delete a directory that is no worktree at the task worktree's path.
// The delete happens once the removal left the pair gone.
// A failed delete returns an error wrapping fabricengine.ErrStrayPathKept;
// a delete that removed a directory sets StrayPathDeleted on the result.
//
// ErrPairNotFound is the done post-condition of both phases:
// a teardown re-entered after a completed removal reports done;
// one re-entered after an interruption finishes a half-removed pair.
//
// EndGoneSession ends the session of a pair whose task worktree vanished with no teardown.
// It also deletes the launch scripts, strand identity records and removal log kept for that worktree outside it.
// It leaves the rest of the pair.
//
// # Submodule work
//
// No archive or snapshot covers work that only a submodule of the pair holds, such as a commit it never pushed.
// Both phases therefore refuse a removal with Request.Force while a submodule holds such work.
// The error wraps ErrSubmoduleWork and names the submodule.
// Request.DiscardSubmoduleWork, for a removal the operator asks for, lifts that refusal.
// Without Force the removal's own refusal covers the work.
//
// # Standing landings
//
// Every removal refuses with ErrLandingStands while LandingStands reads true for the pair:
// a landing of its run is still owed, the pair carries other runs' landings,
// or the parent's branch has an unrecorded landing commit of the run that origin lacks.
// Teardown.Run, RemovePair and EndForCancel refuse this way, and such a refusal touches nothing.
// A successful RemovePair removes the pair's push ledger entry, with the records commit it held back.
//
// # Pull request
//
// A pair torn down unlanded leaves no open pull request that looks like pending work.
// RemovePair and EndForCancel close the run's recorded pull request.
// RemovePair leaves it open under an owned_elsewhere Request.Verdict, since the run goes on at its owner machine.
// A merged or closed pull request is left as it is.
// A task worktree already gone has no record to read, so a Warn says a pull request may stay open.
// A failure logs a Warn and never stops the teardown.
//
// # Run mail
//
// After a successful removal, RemovePair drops the hub's unread creel mail tagged with the removed pair's slug.
// The drop goes through the dropper `InstallRunMailDropper` sets,
// since importing creel would make an import cycle in its client tests.
// With no dropper installed nothing is dropped, and a failed drop never fails the teardown.
//
// # Session temporary directories
//
// An agent session and its subagents keep temporary files outside the worktree, in directories the engine makes.
// After a successful removal, RemovePair removes those of the ended sessions that ran in the pair's worktree.
// The engine names the directories from its sessions' own records, so no other directory is touched.
// One that a live session records or a live process uses stays, and a failure never fails the teardown.
// Bound: on Windows the use of a directory cannot be read, so every directory stays there.
// Bound: a pair removed with no RemovePair, or with its sessions' records gone, leaves its directories.
//
// # Log archive
//
// RemovePair copies the pair's trace logs and `verify-<n>.log` files into `fabriclayout.LogArchiveDir`.
// It copies them before the removal.
// It writes one timestamped entry per teardown under the pair's slug.
// The archive never fails or delays the teardown.
// Each teardown first prunes entries older than 30 days.
//
// # Sandbox clear
//
// A hardener run builds sandbox hubs under the worktree's `lymdirs.HardenSandboxDirName` folder.
// Their processes and tmux servers would outlive a removed worktree.
// RemovePair runs `lym harden sandbox clear` in a worktree that holds that folder, before the removal.
// A failed clear keeps the worktree and returns an error naming the way forward.
//
// # Board claim
//
// After a successful removal, RemovePair settles the board entry of the removed pair's slug,
// so no route leaves a run's claim behind.
// A landed run's entry is marked done, and so is a review pair's whose subject is gone.
// Landed is the request's Landed flag or a Finalize Done in the status history.
// A task worktree already gone is not landed.
// Otherwise the entry is settled from the batten run's state:
// a run never seeded, or one paused, blocked, failed or awaiting, clears it; a done run marks it done.
// A running run holds the claim while it has a live lifecycle owner, and the settle only warns.
// With no owner alive the claim is still kept, and the warning names `lym batten cancel <slug>`.
// A board or status read failure warns and writes nothing, and a failed removal settles nothing.
// A removal with Request.LeaveClaim set settles no claim; the caller clears it.
// A run whose Finalize merged but failed its done mark holds no Finalize Done,
// so its entry ends cleared, for the operator to mark done with `lym board set-status`.
//
// # Batten follow-up
//
// A removal leaves the batten run record of the pair's slug standing.
// The exceptions are a cancelled run's record and any record of a request with DropRunRecord, which go with the pair.
// BattenFollowUp words the step that settles a record left standing:
// the batten cancel before Land, the batten run at Land, and nothing with no record or past Land.
// Teardown.Run sets Result.Warning to it after a successful removal of a request without LeaveClaim.
//
// # Run FSM inputs
//
// ReadRun reads a slug's tracked records and the act rule's machine-local inputs once.
// It reads the pair's child record from the task worktree when the pair stands here;
// otherwise it reads origin's fetched records.
// It never reads a cache a fresh machine lacks.
// It reads a running child's park mark from its plan-ahead record:
// at the committed HEAD of the pair's records checkout when the pair stands here.
// Otherwise it reads the record at origin's records branch tip.
// A record that does not decode reads as holding no mark, with a warning, so a cancel can still end the run.
// Every other reader then sees that run unparked too.
// For a parked run it also reads whether the board entry waits on a project removed before it landed.
// A RunListing reads many runs of one moment as ReadRun does.
// It reads them against one reading of the board's entries, the owners and this machine's name.
// Its ReadPushed reads a run as with no pair standing here,
// so a run another machine owns is read from its fetched records even beside a local pair.
// ReadRunPulled is ReadRun behind a pull of the hub's Bolt, so a hold another machine wrote is read.
// An unreachable origin reads the local Bolt; any other failed pull is an error and reads nothing.
//
// # Local mode
//
// Request.Local removes the pair with no origin step and no board read or write,
// so the claim settlement is skipped whole.
// A busy teardown lock or records write lock surfaces from RemovePair as fabricengine.ErrPairBusy.
// In local mode, with RefuseWhenBusy and a zero QuietWait,
// a busy driver is ErrDriverBusy at once with nothing ended, unless its Verdict skips the driver checks.
//
// Request.Snapshot is the force case, in local and origin mode alike.
// It keeps the uncommitted paths of the pair's task and records worktrees under a local snapshot tag before the removal.
// A snapshot refused busy, or an AfterSnapshot error, returns with nothing removed so a re-run still qualifies.
// The force case passes Force and no RefuseWhenBusy.
//
// # Cancel phase
//
// EndForCancel is the cancel phase, run from the prime.
// A cancel ends the holder instead of waiting for it,
// so it skips the quiet wait, the removal refusal probe and the pre-end run-lock wait.
// It ends the run's owned processes under the prime's and the pair's records write locks.
// CancelRequest.AfterEnd runs after those processes are ended,
// and before the drift capture job, the strands, the loop, the run lock and the session are ended.
// Locks and waits are bounded by CancelLockWait.
// Survivors, a held lock or a held driver lock refuse with ErrDriverBusy.
// With CancelRequest.Keep the teardown's loop-lock mark is withdrawn; without it the mark stays for the removal.
// Every refusal names `lym batten cancel <slug>` as the way to run the phase again.
// The removal after a cancel without Keep is RemovePair with Request.LeaveClaim.
// That removal sets Request.DiscardTaskBranch.
// The removal's own steps then delete the task branch only at a tip the parent branch contains,
// and the discard archives any other tip before it deletes the branch.
// The cancel waits on neither the task branch's discard nor the removal's other remote steps.
//
// # Origin seams
//
// `Teardown.OriginSeams` builds the seams the origin reconcile takes by injection.
// `LivePair` is the negation of the quiet rule's probe.
// A slug a live hub pause entry covers reads not live, since its driver is interrupted.
// `Teardown` runs the local mode with RefuseWhenBusy under the ended verdict.
// A driver lock or run lock still held after the end comes back as the report's busy flag, never an error;
// nothing is removed.
// The force case is a live wake-written pair pause entry or an earlier snapshot tag.
// It passes Force and Snapshot and no RefuseWhenBusy, so a busy driver is ended,
// and a pair whose submodules hold work found nowhere else stays with a warning and an error naming the submodule.
// `OwnerOf` reports whether another machine owns a slug.
// It returns every identity or decode error, so no owner is compared with an empty name.
// A nil `SeamOptions.Machine` builds no `OwnerOf`, so every entry stays owned here.
// `HubSeamOptions` fills the hub's seam fields from live reads and leaves the wake-hold fields nil.
//
// # Ending a subject owned elsewhere
//
// EndSubjectProcesses ends every process this machine runs for a subject another machine now owns.
// The subject is a beam, or the hub's root for runproc.HubOwner.
// The registered runs whose adopt subject it is end first, then the subject's own processes;
// the subject's dobby ends last, only when endDobby is set.
// A run whose subject cannot be resolved is left alone and logged.
//
// # Handing a run over
//
// PushRun is the one push of a run outside fabric.
// A push of a run's pair stops short of the records commit a landing holds.
// A push of a beam holding landings stops its code side below the oldest one, unless its caller sets the ceiling.
// A rejected records push that meets another machine's takeover entry for the run gets a hand-over, not a replay.
// A rejected push of the prime's records hands over every batten run taken over on origin, then pushes the rest.
// HandOver ends the processes this machine runs for the run, archives the local tips,
// moves the owed code tip and writes the hand-over mark.
// Unless the caller runs inside the pair, it removes the local pair; inside the pair the parent's dobby removes it.
// While the run's landing entry stands, it keeps the pair until that landing is dropped.
// Its error wraps fabricengine.ErrHandedOver and names the new owner, so the caller stops.
// A failed step returns its own error before the mark is written, and the next rejected push hands the run over again.
//
// HandOverOwnedElsewhere hands over a run another machine owns, from this machine's side.
// With no takeover entry on origin's record it first pushes the prime's records and the run's pair.
// A failed push returns its error and archives nothing.
//
// # Leftover pairs
//
// RemoveHandedOverPair removes the pair of a run this machine handed over from inside that pair.
// It ends the run's processes and the pair's reed session, and removes the pair in local mode with force.
// RemoveOrphanPair removes a pair only when no board entry or batten run names it and it has no live process.
// It archives the code and records tips under owner archive tags before it tears the pair down.
// In a hub with no origin those tags stay in the local repositories.
// Neither settles a board claim or touches a batten record, and a failed archive removes nothing.
//
// Both also look for submodule work before they start, so a pair that stays keeps its processes and gets no archive tag.
// HandOver and RemoveBenchPairs leave such a pair standing with a warning.
//
// # Review pairs
//
// A review pair stands over another author's branch.
// IsReview tells one from its origin record, its board entry or its run's review record.
// Both its branches carry that branch's name, which origin may hold for the author's own pair.
// Every removal of one therefore takes no origin step, whatever its request asks:
// it is removed locally, with its records kept under a local set-aside tag.
// The board claim is settled as for any other pair.
// A landed or forced removal of one goes over its uncommitted paths, which a local snapshot tag keeps.
// A landed removal counts as forced, so it too keeps a pair whose submodules hold work found nowhere else.
//
// RemoveBenchPairs removes the bench pairs a run's darn writer made, slugs `<slug>-b<N>`.
// It archives and removes each the orphan way, but it ends a live process instead of refusing it.
// It leaves standing a pair whose slug a board entry or batten run names.
//
// # Quiet rule
//
// A pair is quiet when its Go-driver lock, its run lock and its loop lock are free.
// With Request.QuietAtQuestion, a pair is also quiet when at least one agent is idle at a question.
// Every other agent of the pair must then be dead.
// An agent is at a question when it asks one, or when its turn ended without its run's output files.
// A busy driver's refusal names the slug's live owned processes by role and pid.
// It also names the way forward:
// retry once the driver has written its report, or `lym tender pause <slug>` and remove again.
// A pair whose task worktree is gone, meaning not a registered linked worktree, is quiet by exception:
// the session is ended by exact name with no wait.
//
// # Ending before a bare session end
//
// EndBeforeSessionDown ends a run's processes before its session is ended with no teardown.
// It reads only local state and makes no network call.
// A run passes when it is not running or has a live pause entry or a done board entry.
// So does a run with a Finalize Done and no live batten.
// A run judged parked from its committed park mark is not held by a dobby between passes:
// It passes when all of these hold.
// No batten process is registered.
// No Go-driver lock is held and the loop lock is free.
// It then ends the slug's registered processes, sparing the dobby, the orch and teardown children.
// The dobby is spared because a beam's dobby serves its member runs.
// The end is marked as one the run's next driver resumes, unlike the end of a teardown, a cancel or a hand-over.
// A running, unpaused run is refused with an error wrapping ErrRunRunning and nothing ended.
package pairteardown
