// guarddoc.go holds the package documentation's sections on the intake and on what an agent's session may write:
// a run's agents, the intake strand, the triage strand, and the warning on steps a run is refused.

// # Intake
//
// Intake reads the hub's own GitHub repository.
// An issue reaches the board as an imported note or folded into an existing entry, and is then closed.
// An entry records the issues it came from in its issues field, and an issue already recorded is never imported twice.
// The caller converts a fetched issue into InboxIssue and makes every network call outside the board lock.
// The hub trusts the account of its token and each login `board.intake_trusted_logins` lists.
// An issue any other account wrote to is refused with WaitsForVetting until the operator vets it.
// The caller passes the trust verdict in from the read that fetched the text.
// Only the operator's or an orch's session may pass ImportRequest.VettedComments, and the import is then an ordinary one.
// It is the number of comments the operator read, and an issue that now holds another number is refused,
// so a comment added after the vetting never reaches the board unread.
// The caller names in ImportRequest.EditedSinceReading each text changed since the operator can have read it,
// and any such text refuses the import too.
// Both refusals wrap ErrVettingOutdated.
// ImportResult reports an issue with a blank body and an issue naming paths under a worktree's `.lym` directory,
// so the caller can flag them.
//
// # Run agents file notes, never tasks
//
// Only the operator decides what becomes a task, so a run's agent may file a follow-up as a note and never as a task.
// Config.StrandName names the writing session.
// A name carrying a task slug under any role but the orch's is a run agent's; every other name is unrestricted.
// The triage strand a triage record names is the one run agent that creates tasks, within its guard below.
// A run of another hub that owns this board's hub as a sandbox creates tasks too, as Config.SandboxOwnerRun reports.
// Board.SandboxOwnerRun gives the same report, for judging a write the board does not guard.
// The write critical section refuses a run agent's net change that leaves a task whose slug held no task before.
// The refusal names the session, the entry and the way forward, a note with "kind":"note".
// It also refuses a run agent's net change that takes a task out of draft, a project's release of its members included.
// It refuses one that replaces a run status by any other status but done.
// It refuses one that gives a done task or project another status or kind.
// The triage strand and a sandbox owner's run are excepted as above.
// So are the status writes lym makes itself, through SetStatus, SetRunStatus and ClaimRunStart.
// A dobby's run relay, signed `<shortname>:RELAY` or `<shortname>:<slug>:RELAY`, writes only a user note:
// the write critical section refuses its net change of any other entry, or of a note into one.
// A dobby's autonomy module, signed `<shortname>:AUTONOMY` or scoped to a beam, only removes notes:
// the write critical section refuses its net change of anything but a note it drops.
// The removed slugs dropped from other entries' waits count as part of that removal.
// A dobby's board-tidy agent adds no wait to a task, and drops only one between two open tasks that name no common file.
// The write critical section refuses such a drop when it alone orders two tasks that overlap.
// The two tasks the dropped wait joins may be left unordered where their overlap rests on a directory alone.
// It likewise refuses the removal of an open task that alone orders two tasks that overlap.
// Each guard trusts the name its caller passes, so it stops a mistaken write, not a determined one.
// The replay of a local commit never runs it.
//
// A note that an agent of a run of the board's own hub adds carries `filed_by`, the slug the session's name carries,
// so the triage can tell a run's follow-up notes from the others.
// Config.HubShortname names that hub; a run of another hub stamps nothing, as its slug names no entry of this board.
// Only the write that adds the note stamps it, and no write changes it.
// A payload naming it is refused as an unknown field, and the replay carries it with the added note.
//
// Such a note whose payload has no `project` key goes into the project of the run's entry:
// the project a task names, or the entry itself when it is a project, as a beam is.
// The upsert, the batch upsert and the merge do so, and their report names the project and how to choose another.
// A payload that names a project keeps it, and an empty one leaves the note in the root;
// a merge still gives the note the project of the first entry it removes.
// The note stays in the root when the run's entry has no project.
// It also does when that project is done, off the board or held by a run, since it then takes no new member.
//
// # The intake strand
//
// The intake agent's strand writes the board only within the four outcomes of its listing.
// Config.IntakeListing reads the intake record for such a session,
// and the write critical section judges the write's net change against it.
// While the record names the strand, three changes pass.
// The first is a new note naming only issues of the listing.
// The second is a label-only change that adds module labels to a note.
// The third is an import of an issue of the listing as a new note or folded into a note.
// An issue of the listing a read saw untrusted passes neither the first nor the third.
// Every other change is refused naming its way forward, and so is every write once the record no longer names the strand.
// The guard trusts the strand name its caller passes,
// so it bounds an agent steered through lym's verbs, not a process that forges its name.
//
// An entry an older build imported unvetted from an issue an outsider wrote to carries `outsider_text`.
// No import sets it, and the triage leaves an entry that carries it out.
// A merge sets it on the kept entry when any merged entry carries it.
// A recurring filing sets it on the task when its note carries it.
// No write clears it, and a payload naming it is refused as an unknown field.
// The replay merges it as sticky: a side that set it wins.
//
// # The triage strand
//
// The triage agent's strand writes the board only within the writes its record, a TriageRecord, opens.
// Config.TriageListing reads that record for such a session,
// and the write critical section judges the write's net change against it, after the draft rule has run.
// A create write makes one note of the listing a draft task of recipe darn or motif and profile speed, light or solid.
// That note is not parked, carries no outsider text and waits on no open note;
// a wait on any other entry stays in the task's depends_on, and the queue holds the task until it lands.
// It may change the task's body, labels and touches, and keep its project or take a removed note's.
// It may clear the priority, and it drops the note's goal_need, which no task carries.
// A create write that folds in other notes may also change the task's title, so a bundle's title covers every note in it.
// It may remove other notes of the listing without outsider text that wait on no open note.
// It folds them in as a merge does: their issues, and in the write's payload their depends_on, join the task's,
// and a project order naming one of them names the task in its place.
// A skip write sets triage_skip on a note of the listing that carries none, and changes nothing else.
// A mark write likewise sets goal_need to can_wait on an unmarked note under an approved goal.
// A release write is open while the record's Releases is set.
// It changes only the depends_on and touches of a draft task of the listing and that task's release from draft.
// It may also add a bug task of the listing to the depends_on of an open enhancement task that no run holds.
// The two tasks must overlap, and nothing else of the enhancement changes.
// A task labelled feature is released only under a project's approved goal.
// Every other change is refused naming its way forward.
// So is every write once the record no longer names the strand or marks it ended.
// A listed note the board no longer holds as a note is refused with the way forward to report it gone.
//
// # Steps outside a run
//
// A run's session is refused cloning a hub and writing hub-wide config.
// It is also refused creating tasks, and adding or removing a worktree, on another hub.
// The exception is a hub its own hub lists in `creel.sandbox_hubs`:
// the run may write that hub's hub-wide config, bar its `creel.yaml`, and create tasks on its board.
// It may also set a task's profile there, but adding or removing a worktree there stays refused.
// It may release a draft task, change a run status and reopen a done task or project there too.
// Every write that files a task or changes one reports a steps warning in its result:
// the upserts, the batch upsert, the merge, the promote and the raddle filing.
// A task warns when a paragraph of its body holds the words of such a step, such as a form of clone beside the word hub,
// and the task is new, its body changed or it did not warn before, as a note made a task does not.
// A status change reports no steps warning, so a task SetStatus reopens does not warn;
// an upsert or merge that reopens it does.
// The warning names the steps found as the operator's or the hub orch's, to take before the run starts.
// A task whose run is a hardener run, by its own recipe or the board's default, is exempt.
// A hardener run clones hubs inside its own worktree.
// The check reads wording, so it can warn on a body that only describes such a step; it never refuses the write.
//
// The same warning also names each refused gate call:
// a `lym gate test` call a task's body asks of its run that the hub's gate refuses a run's agents.
// Config.GateCallRefused judges each call, and a nil one judges none.
// The way forward is to name the package or the one test whose run counts as the proof;
// or to move the call into the steps the operator or the hub orch takes.
// The hardener exemption does not apply to such a call.
// Each of the two kinds is judged on its own, so a task that warned of one still warns when it newly names the other.
package boardengine
