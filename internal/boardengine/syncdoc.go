// syncdoc.go holds the package documentation's sections on how a write is locked, pushed, recorded, stored and replayed.

// # Concurrency and sync
//
// Board sequences all mutating operations with a file lock.
// A write's commit holds every file of the board with an uncommitted change,
// so no render is left for a later pull to trip on.
// A render that fails after the save fails no write, since board.json already holds it:
// the write returns its result and logs a warning naming `lym board rerender`.
// Some writes also return that warning, with the render's cause.
// Those are the upserts, the batch upsert, the merge, the promote and SetDeps;
// so are SetStatusReleasingProject, RemoveTaskReporting, Rename, Prune, ImportIssue and MoveInQueue.
// Exceptions to the background push are:
// the run claim, the owner write, a landing's `done`, the plan-ahead mark and the machine registry and hold writes.
// After every other write, the board's pusher pushes the write's commit to the remote,
// and the write returns without waiting for it.
// A pull of the board commits first each board file a write left uncommitted, as one that ended before its commit does.
// Those exceptions each pull the Bolt first, commit and wait for their push.
// The wait ends once origin holds the write's own commit, whichever process pushed it.
// Commits other writers add meanwhile do not prolong it.
// The exception is a commit that another process's replay, or a board sync of a later attempt, wrote anew.
// The one exception to that wait is a run claim whose push is still deferred after its retry:
// the claim stands committed, and the board's pusher carries it.
// Any other of them whose push stays deferred after its retry keeps trying,
// so a burst of other writes holding the lock is waited out.
// Only a push still deferred once a bounded number of attempts ran out returns an error wrapping ErrPushDeferred.
// The board's pusher then carries the commit, and a re-run of the write goes through once origin holds it.
// The exception is a machine registration, whose re-run waits for no push.
// Read methods (Get/List) do not take the board's write lock and persist nothing.
//
// Board.Expecting returns a copy of the board that expects one entry's revision, which Board.View gave a viewer.
// The write section checks it under the lock.
// A stale check refuses with a *StaleEntryError and writes, renders and syncs nothing.
// It refuses a revision whose entry was removed or changed, and an empty revision, a create, whose slug exists.
// The check covers only the entry it names.
//
// The push path talks to git through fabricengine.Bolt, never hand-rolled gitexec calls.
// The board's pusher is `lym loom pusher --board` or, in the dobby, the same pusher inside it.
// Its Board.PusherSync pushes once per interval in force.
// It also commits what other writers of the Bolt checkout left uncommitted.
// It waits for the board's push lock only for a bounded time,
// and a lock still held leaves the push owed for its next attempt.
// Under a pause it yields, leaving the change for the next start.
// `lym board sync` is the operator's verb for a synchronous backup.
// The board's owed push ends once the board is level with origin after a push of its checkout.
// Such a push is one by that verb, a pushed write, a hub-wide config commit or the shortname record.
// The hub's sync age therefore counts only what is still unpushed.
//
// # Event record
//
// A write through the write section that changes an entry appends one event to the hub's event record.
// The event carries the actor, the net change and the why WithWhy gave.
// A replacement of an entry's stored decision record is part of that change, even when the entry stays as it was.
// A merge names each entry it removed as merged into the entry it upserted, and its event names that entry.
// An intake import names its issue, and whether it made a note or was folded into an entry.
// SetRunStatus, a run's own status write, makes none, and neither do the pulled writes outside the section.
// The board's pulls and pushes record each local change a Bolt replay lost or refused.
// A change is recorded once, however many of them see it.
// Each such event names the replayer, and names a board entry only for a change the board's own replayer reported.
// A failed record is logged and never fails the write that made the event.
//
// # Storage
//
// Board lives at weft:main, never a separate repo.
// Every warp branch <branch> pairs with a weft branch <branch>-weft, with no exceptions,
// so the unsuffixed name is never claimed by the pairing convention and is reserved for board.
// The long-lived "prime" worktree is the only worktree that checks out two weft branches at once:
// its own <name>-weft companion and weft:main.
// weft:main has no corresponding warp branch, so its commits carry no Warp-SHA trailer.
//
// # Replay
//
// FabricReplay is the board's Bolt replayer, named `board`.
// It is also the run ledger that gives the ended set and the owners.
// It claims `board.json`, the render outputs and the `design-<slug>.md` and `decision-<slug>.md` files at the Bolt root.
// It also claims the files directly in a raddle store directory, and the stored dossier reports.
// Apply re-applies a local board commit onto the board checked out at origin's tip, one change at a time.
// A change passes the kind, label and dependency checks and the run lock, and an add passes the slug rule too.
// The record of other hubs' entries merges by dependency: what the commit added or changed lands on origin's.
// A wait origin holds as landed stays done unless the commit itself reopened it.
// A removal or a change of a project's kind is refused while an open entry names the project as its project.
// A change to an entry that a check refuses is tried again after the commit's other adds and changes.
// Removals and those kind changes apply after the other entry changes, so their order in the commit decides nothing.
// A removal that lands drops the removed slug from every ahead_of and order, and hands its handles to its successor.
// A dossier the commit closes stays open when none of the work that names it landed.
// The removal of a report is lost while an entry on origin names its dossier.
// A link the replay adds to a dossier whose report origin no longer stores is dropped and reported lost.
// The promotion, park, task-creation, dossier link and raddle store rules run only on a direct write.
// The one exception is the release of a raddle-filed draft whose park the replay leaves lifted.
// An added entry takes the next id of origin's board.json, and keeps only the local handles origin can give out.
// A decision record the commit writes for an entry origin does not hold is reported lost and not written.
// A path of any other shape is refused.
// The commit's `store.json` may record as filed an entry whose add the replay refused or lost.
// Then the store directory's files are set aside and reported refused.
// That keeps origin from holding the done marker without the entries it marks.
// Origin's side is kept and the local value is reported lost when origin removed the entry;
// or when both sides changed the same field or design file since the merge base.
// A change a check refuses is reported refused, and so is a later change depending on an entry a refused change added.
// A commit whose holds differ from its parent's is refused whole when origin gained a hold of another machine.
// The replay takes neither the board lock nor the push lock, spawns no sync, and writes nothing when no change survives.
package boardengine
