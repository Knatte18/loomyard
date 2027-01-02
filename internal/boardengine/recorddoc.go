// recorddoc.go holds the package documentation's sections on what a run leaves on the board:
// the follow-up notes, the decision record, the Sketch, the dossier and the raddle store.

// # Follow-up notes
//
// The write that releases a task under the research label files its follow-up note, a user note that waits on the task.
// The study's result reaches the operator through that note, whoever released the task.
// None goes to an evaluation, a groundwork study, a review of a branch or a task whose followup_off is true.
// An open user note that already waits on the task is taken as its follow-up note, and none is filed beside it.
// The task records the note's slug as followup, so a release made again files no second one.
// A done task that is released again gets a note for its new run.
// A research task that already stood released when this rule came gets its note at the next write of the board.
//
// The note's slug is the task's slug, in a form a new slug can open with, then `-decisions`.
// Where that passes MaxSlugLength, the task's part is cut short, and a hash of the full slug goes before `-decisions`.
// A number follows when another entry holds the slug.
// The note joins the task's project, and it takes the task's outsider mark, since it carries the task's title.
// A note that still holds the body lym filed is marked as one that can wait once it stands under an approved goal.
// This covers a goal approved after the note was filed.
// Its run marks it `needed` when a decision holds the goal.
//
// The run of the task writes the note's body, and that write stamps followup_written on the task.
// A write that sets the text a note already holds counts too, once the note no longer holds the body lym filed.
// The run's own session cannot close or remove the note, nor take its user label:
// the operator settles it, or an orch on their word.
// followup_stub marks a note that still holds the body lym filed.
// Such a note is removed when its task is abandoned or removed, or stops owing a note before a run holds it.
// A note that stays when its task is abandoned or is no longer a task stops waiting on it.
// Every key here but followup_off is output only, and the replay merges each as a field.
//
// # Decision record
//
// An entry whose run's Discussion was approved carries the discussed flag.
// Its decision record is the file `decision-<slug>.md` beside board.json, at the Bolt root.
// The file follows its entry through a rename, and a remove, a prune or a merge that drops the slug removes it.
// The file is no render output, so a render never deletes it.
// RenderToDisk renders a flagged entry whose file is missing as unflagged, so no board file links a missing record.
// Only lym writes the flag and the file, and a payload may carry discussed only as the entry's stored value.
// Every write of the record file stamps `record_body_sha256` with the sha256 of the body the write leaves.
// A payload naming that key is refused.
// A crash during StoreDecisionRecord can leave a file with no flag, never a flag with no file.
// It bypasses the run lock for the flag, the stamp and the file alone.
// It refuses an absent entry and a done entry, and the done refusal matches ErrRecordEntryDone.
// Board.DecisionRecord reads without the lock and answers found only when the entry exists, is flagged and has the file.
// A run of a discussed entry reads its stored record and never its body;
// so Board.UpsertTaskReporting warns when it changes the body of an open entry whose record file exists.
// The write still lands, and the warning is silent when the new body is the one the stamp records.
// LoadConfig refuses a board.design_prefix that would render a design file onto a record file's name.
//
// Board.UpsertTaskWithRecord, behind `lym board upsert --record-file`, replaces an existing entry's stored record.
// It refuses a run agent's session, a new entry, an entry with no stored record, a done entry and an entry a run holds.
// It also refuses an entry whose task worktree stands in the hub or whose weft branch its caller's probe reports live.
// The guard does not see a run started after its check.
//
// # Sketch
//
// An entry whose Discussion-only run ended with its decision record approved and stored is a Sketch.
// A Sketch is a note of the built-in type `sketch`, handle letter S, which never runs.
// Board.MakeSketch makes an entry a Sketch in one write.
// It keeps its title, brief, body, project, issues, Created date and discussed flag.
// It drops its run and recipe fields.
// It writes nothing for an absent, done or already sketched entry.
// An entry that another depends on stays depended on: the dependent waits until the Sketch is promoted and lands.
//
// A Sketch becomes a task only as a raddle run's entry:
// Board.PromoteTo with recipe `raddle`, or with no recipe, makes the task in one write.
// The write keeps the decision record, the discussed flag and the sketch label, and releases the task.
// A raddle task waits on nothing, since its run only splits the record into tasks and reads the board as it stands:
// a write giving an open raddle task a depends_on slug it did not hold before is refused,
// and the filed parts carry the waits.
// A merge that moves a wait the task already held passes.
// PromoteTo warns, and still promotes, a Sketch whose body no longer matches its `record_body_sha256`.
// Two write rules close every other way.
// A write that makes a discussed note with a record file a task must carry:
// recipe `raddle`, the discussed flag and the sketch label.
// A write without them is refused with the plain `lym board promote` as the way forward.
// The sketch label is refused on a task whose recipe is not `raddle`, or on a project.
// That refusal applies only to a write that adds the label, makes the entry a task or project, or changes its recipe.
// The Bolt replayer never runs the promotion rule.
//
// # Dossier
//
// An entry whose run studied whether something can and should be built ends as a dossier.
// A dossier is a note of the built-in type `dossier`, handle letter D, whose body is the study's whole report.
// Board.MakeDossier makes an entry a dossier in one write, dropping its run and recipe fields.
// It refuses an absent or done entry, so its caller never takes a report for stored that is not.
// A dossier never runs and takes no run status, and a write that makes it a task or a project is refused.
// The work it leads to is an entry of its own, whose body holds the conclusion and whose `dossiers` names the dossier.
// An entry may name several dossiers there, and several entries may name one.
// The write that leaves a task or a project naming an open dossier marks the dossier done.
// It also moves the wait of each open entry on the dossier onto the open work that names it.
// A moved wait that closes a cycle, names an isolated entry or puts an action's wait in an open beam refuses the write.
// A dossier no task or project names stays open, and one answered with a no is removed.
//
// The report of every dossier an entry names is stored beside board.json, as `dossier/<slug>.md`.
// Board.DossierReport reads it, also once the dossier has left the board.
// Prune removes a report once its dossier is off the board and no entry names it.
// A slug whose report is stored is taken by no new entry,
// and its dossier is not renamed while an entry names it.
// The entries a raddle run files name the dossiers of the run's entry.
// An entry a merge keeps names those of the entries the merge removes, and each dossier it removes.
//
// # Raddle store
//
// A raddle run that files a Sketch's entries keeps a store on the Bolt beside board.json.
// The store is the directory `raddle/<sketch slug>/` (RaddleStoreDir).
// `store.json` is written last as the filing's done marker.
// Prune removes a Sketch's store directory once the board holds neither the Sketch's entry nor any entry it filed.
// Until then the store outlives the entries prune removes.
// RaddleStore.Holds answers the entry of the Sketch slug, or of the Sketch whose `filed` holds the slug.
// The write critical section refuses a write that makes a slug the store holds, whether or not the pair slug seam is set.
// The exception is a made entry that carries a store entry's Sketch slug and that entry's recorded created stamp.
// A store file that cannot be read refuses only a write that makes a slug.
// The refusal names the file and `git -C <bolt> checkout -- <path>` as the way forward.
// The Bolt replayer never runs this rule.
// PlanReleases plans the draft releases to offer the orch.
// It leaves out a draft the store lists as filed.
// A board commit from a machine that had not yet pulled the store can land an entry under a held slug on origin;
// only a raddle entry is caught, at its run's start.
//
// Board.MergeTasks refuses a merge that removes an open entry a Sketch filed while losing a decision id of its record.
// Such an id is lost when no record of an entry the Sketch filed and the merge leaves on the board holds it.
// The entry the merge keeps counts as one, whatever Sketch filed it.
//
// The Board methods of a raddle run, named below, are each one write.
// FileRaddle files a Sketch's approved entries.
// It writes nothing when its done marker is present.
// Otherwise it re-checks the entries and the store, wrapping a refusal in ErrRaddleRecheck.
// It releases every part that stands under no park, so each can start once its waits have landed;
// a parked part stays draft until the write that lifts its park releases it, and the run's own entry stays open.
// A filing whose project is still to be made a beam files its parts draft.
// ReleaseRaddleParts releases them once the beam exists.
// Every filing moves each open entry's dependency on the run's entry onto the filed parts no other part depends on,
// and a refusal of that move is wrapped in ErrRaddleRepointRefused.
// EndRaddleEntry marks the run's entry done.
package boardengine
