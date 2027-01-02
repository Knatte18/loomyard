// queuedoc.go holds the package documentation's sections on when a task may start:
// the draft status, the park, the release queue and the siblings that overlap.

// # Draft
//
// Every new task and action is `draft` (StatusDraft), by one rule at the write critical section:
// after the mutation, each entry of either kind whose status is empty (IsEmptyStatus) becomes `draft`.
// An entry that was a task or an action before the write keeps an empty status the write left untouched.
// A task or an action is released by a null status, through `lym board set-status`, an upsert or a merge's `set_status`.
// Board.SetStatusReleasingProject, behind `lym board set-status`, also releases a project's family:
// each direct draft member task, validated as its own release, and one failing refuses the whole write.
// No other write releases a member.
// A write may release the tasks it makes, naming their slugs.
// The owner write and the replay of a local commit run no draft rule.
// A write that releases an arras task with no stored decision record is refused.
// The recipe is the task's own or the board's default.
// Arras runs only after a motif run has discussed the work and stored its record, and the refusal names that run.
// For a bug or enhancement task with no motif reason, it names the darn recipe first and the motif run with a reason.
//
// # Park
//
// The parked field holds the operator's reason for parking an entry of any kind; empty means none.
// Parks answers the park an entry stands under: its own, else that of its nearest parked project.
// The operator, who writes with no strand name, parks an entry or lifts a park.
// An orch thread does the same on the operator's word.
// The write critical section refuses that write from every other session, such as a run's agent or a triage strand.
// Removing a parked entry that is not done lifts its park.
// It refuses every write that releases a task or an action standing under a park, the operator's and an orch's too,
// so a park an orch sets holds against the orch's own later releases.
// The refusal names the park's reason and the upsert that lifts it.
// A raddle filing therefore files a part under a park draft,
// and the write that lifts the park releases each draft task it held that the raddle store lists as filed.
// A task released before stays draft, as does a part of a beam-shape filing while its project is no beam.
// While that store is unreadable, a write lifting a park over a never-released draft task is refused.
// A park is no scope change, so a run-held entry takes it, and the replay merges it as a field.
// The replay of a local commit releases such a part too, when its filing and the park lift come from two machines.
// It judges the part parked when origin's entries or the commit's put it under a park.
// A park the commit adds counts only when its parent held it.
// It reads the raddle store as the commit's store files leave it.
// While that store is unreadable, the replay releases none and logs a warning.
// A merge that upserts a removed slug again keeps its park unless the payload names `parked`.
// `lym board list` carries the park each entry stands under as `parked` and the entry carrying it as `parked_by`.
// The triage_skip field holds a note's reason the triage with auto on leaves it out; empty means none.
// Any session sets or clears it, and a write that makes the entry a task or a project drops it.
// The replay merges it as a field.
// The motif_reason field holds the stated reason a bug or enhancement task runs the motif recipe; empty means none.
// A write is refused that leaves such a task with no reason on the motif recipe, its own or the board's default.
// A task that stood so before the write still takes other writes.
// A run's agent session cannot set, change or clear the reason, and the replay merges it as a field.
//
// # Release queue
//
// The released tasks of one parent, a beam or the prime, form its release queue, and its dobby starts them in that order.
// A queued task is a task with an empty status (Queued).
// A task a dependency, an owner or a hold keeps waiting therefore keeps its place.
// It starts ahead of every later release once nothing holds it.
// QueueOrder runs an open front task first, then the oldest release first, ties in store order.
// A task's release stamp, `released` in board.json, is the time the queue reads, and its created date when it has none.
// A task with neither runs after every dated one.
// A merge that upserts a removed slug again keeps that entry's stamp, and so its place.
// The write critical section stamps a task the write releases.
// Such a task is one the write leaves with an empty status from draft, done or no task.
// A task back at an empty status from a run status keeps its stamp.
// The release of an action stamps it too, and an action takes no place in the queue.
// MoveInQueue, behind `lym board queue`, rewrites stamps to move a task within its queue.
// The task goes before or after another of that queue, or to an end;
// it refuses every agent session but the orch's.
// Only the operator orders the queue, or the orch: on the operator's word, or where the autonomy table gives it the move.
// A stamp is no scope, so a move revises no entry, and a payload naming `released` is refused as an unknown field.
// QueuePositions gives each queued task's place, which `lym board list` and the view show.
// The board files' Queue cell holds a queued task's start number within its parent, and nothing else.
// It leaves out a task a pending dependency holds.
// A dependency on a project removed before it landed holds the task, and the After cell marks it as removed.
// A dependency on another hub's entry stays pending until the record holds it done,
// and the cell names it by its hub's shortname and handle.
// It also leaves out a task an adopt hold holds (Owners.HoldOf).
// A task its parent's open front task holds is left out too; a front task that is running or itself held does so.
// A pause entry and another machine's ownership do not take a number away.
// A task left out has an empty Queue cell, and its release place stays out of sight.
//
// # Siblings
//
// A task or note's touches are the repository-relative paths its change is expected to touch, stored cleaned.
// A task whose run has started is expected to change the paths Config.RunPaths reads for it, when it reads any:
// those its branch changed against its parent and those its plan's cards target.
// Its touches are added while the run has no plan, and when a target of the plan names no path.
// The chaining rule judges two tasks by those paths:
// they overlap when a path of one is equal to or under a path of the other.
// When either has no paths, they overlap on a shared module label instead, a label the vocabulary reports as no type.
//
// A write that gives an open task a depends_on entry it did not have reports its siblings:
// the other open tasks that wait on that same entry and overlap the written task by the chaining rule.
// A sibling judged on labels names the tasks with no paths.
// The writes that change a body or touches also return each directory in the touches whose files the body names.
// A reporting write that closes an entry, done, abandoned or removed, returns the open entries whose body names its slug.
// None of these checks refuses or changes a stored record, and a refused write returns no report.
package boardengine
