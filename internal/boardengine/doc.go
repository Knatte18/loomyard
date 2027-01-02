// Package boardengine provides a one-shot, daemonless file-locked task tracker.
// Reads and writes go through a Board, or through package functions that take a board directory.
// Read is the one read for a caller that decides whether something can start:
// one load gives the entries, the owners, the waits, the goals and the parks,
// and a wait on another hub's entry is always judged by the board's record of it.
// ReadTasks gives the entries alone, and ReadOwners the owners alone.
// Anyone adds notes, the orchestrator curates.
//
// # Where each topic stands
//
// The sections below cover what an entry is and which fields, labels, handles, slugs and dates it carries.
// Each other topic has a doc file of its own:
//
//   - `actiondoc.go`: actions.
//   - `choredoc.go`: chores.
//   - `ownerdoc.go`: the owners, the machine registry and the holds.
//   - `renderdoc.go`: the README and the other rendered board files.
//   - `runlockdoc.go`: the run lock and the landing hold.
//   - `queuedoc.go`: the draft status, the park, the release queue and the siblings.
//   - `goaldoc.go`: a project's goal and budget.
//   - `guarddoc.go`: the intake, what a run's agents and the intake and triage strands may write, and steps outside a run.
//   - `recorddoc.go`: the follow-up notes, the decision record, the Sketch, the dossier and the raddle store.
//   - `syncdoc.go`: the locking and pushing of a write, the event record, the storage and the replay.
//
// # Entries
//
// Board holds one store, board.json, and every entry in it is a task, a note, a project or an action, named by its kind.
// Only a task is claimable, bar a project that is a beam, and every kind but a project carries depends_on.
// A note is an idea or observation that is not yet work to run; Promote turns it into a task once the operator decides.
// A note's depends_on says what it waits for: the board shows it as a task's, and the promoted task keeps it.
// It never makes a sibling, since a note never runs.
// Promote refuses a project, which is made a beam with `lym beam create`.
//
// A project groups entries.
// It carries a type label, and no depends_on, profile or priority; its only recipe is `pawl`.
// A plain project may carry run_settings holding the `beam` module's per-task keys other than account.
// Its member tasks inherit them, and a beam project carries none.
// A write is refused when it gives a project another of those fields, another run_settings key or another recipe.
// The refusal names the entry and the field to drop.
// A task or a note may depend on any other entry: a task, a note, a project or an action.
// A dependency is met once that entry is done:
// a task, an action or a beam when its status is done,
// and a plain project when its status is done or every landing member is done.
// A dependency on a note is met only once the note is promoted and lands, whatever its status.
// The exceptions are an operator step, a note of the user type, and a setup step (IsSetupStep), which closing done meets.
// A landing member is a task or project under the project; a note never lands and holds no project open.
// Removing an entry, like pruning a done one, strips its slug from every other entry's depends_on.
// A project removed before it landed is the exception: its slug stays, and the wait is never met.
// Dependencies.RemovedWait gives the error of an entry that waits on such a project, with the way forward.
// A merge instead moves each unmet wait of an open entry on a removed entry, a project too, to the upserted entry.
// The moved wait is named once, and the upserted entry never waits on itself.
// A running action is the exception: its wait on a removed entry is not moved.
// A merge whose moved wait closes a cycle is refused.
//
// A task or a note may also depend on an entry of another hub's board, written `<hub shortname>:<slug>`.
// `ten:standing-approval` is one; a slug holds no colon, so no dependency on this board's own entries reads as one.
// A write that adds one is refused unless Config.ForeignHub reports the hub as one `lym creel hubs` lists;
// the board writes nothing to that hub.
// ForeignRecord holds each such entry's handle and state, open, done or gone, as the reads of those boards found it.
// board.json stores it under the top-level key `foreign_waits`,
// so every machine judges and names the wait alike and a pruned entry seen done stays done.
// The write that adds the dependency seeds it through Config.ForeignEntries,
// and Board.RefreshForeignWaits refreshes it.
// Each machine refreshes only the waits of the entries it drives.
// Machines that drive different entries therefore never overwrite each other's reads.
// Such a dependency is met once the record holds the entry seen done, and an entry gone unseen done keeps the wait.
// The board files name it as `ten:T3`, its hub's shortname and handle, or by its slug while no read has found it.
// The listings, which agents read, name it by its slug alone.
// Both mark it gone, or unread while its hub's board does not read on this machine.
// The unread mark is a cache under the board's `.lym`, and the board files keep the last handle seen with it.
//
// Membership is the project key on a task or note and the order key on a project.
// A write that sets or changes one is judged, and each refusal names the entry, the field and the slug at fault.
// An entry whose project the write leaves unchanged is never refused, so marking a project done refuses nothing.
// A change of project on an entry whose pair exists is refused naming `lym batten cancel <slug> --remove`.
// Config.PairExists reports whether a pair exists, and nil reads as absent for every entry.
// Config.RunUnfinished reports whether an entry has a run that has not ended, and nil reads as absent for every entry.
// Prune keeps a done project while an entry the same prune does not remove names it in project.
// A remove of a project, or a change of its kind away from project, is refused while a member is not done.
// A member is an entry the write leaves that names the project, and the refusal names each one.
// A merge whose remove_slugs names a project is refused while any surviving entry, done or not, names it.
//
// The beam flag marks a project as a beam, and only the beam verbs write it.
// A payload may carry beam only as the entry's stored value, which is dropped as a no-op; any other value is refused.
// The replay does not apply that rule or the owner rule, so a hand edit of board.json can still set the flag.
//
// The front and on_land fields mark a front task, which Board.FileFrontTask alone writes.
// A payload may carry either only as the entry's stored value; any other value is refused.
// A front task's project and kind are fixed, and a run-held entry takes no change to either field.
// SetOwners writes the beam flag through OwnerRequest.Beam, in the one commit that records the owner.
// It refuses the flag on a project holding an account or run settings, which a beam keeps in its beam.yaml.
// With OwnerRequest.RootDrive it instead clears a self-driven beam's owner and sets its root-driven mark.
// Board.EndBeam clears it for a beam that ends with no landing, leaving a plain project with its members.
//
// The account field names the Claude account an entry's runs take: `auto` or a hub letter A to Z.
// `default` and an account number from 1 to 26 pass too, and a number above 26 is refused.
// It is stored as text, empty for unset.
// A task, a note and a plain project carry it, a note keeps it on promotion, and a beam project carries none.
// It is no scope change, so a run-held entry takes it, and the replay merges it as a field.
//
// The lane field puts a project in a lane, and `fast` (LaneFast) is the one lane; empty means none.
// Only a project carries it, a beam among them, and a write giving it to another kind or another value is refused.
// A lane is no scope change, so a run-held project takes it, and the replay merges it as a field.
//
// The origin_branch field names a branch origin already holds that the task's run reviews.
// The review_pull_request field names the pull request it is the head of, when there is one.
// Only a task of the sampler recipe carries them, or a note until its promotion.
//
// # Labels
//
// Each entry but an action carries labels, validated against the types and labels maps in board.yaml.
// A note carries exactly one type label, and a task carries one or more.
// The sketch type label (SketchType) is built in, since lym itself writes it.
// So is the dossier type label (DossierType).
// So is the user type label (UserType), handle letter U, of an operator step:
// a step only the operator can take, or the decisions that wait for the operator's word.
// An operator step never runs and stays a note, so a write that makes it a task or a project is refused.
// Unlike a dependency on any other note, one on an operator step is met once it is closed done.
// The chore type label (ChoreType), handle letter C, is built in too, and the "Chores" section says which notes carry it.
// A write that carries a label in neither map is refused, naming the entry, the label and board.yaml.
// A Board built from a bare path has no outputs configured, cannot write, and validates no label.
//
// # Handles
//
// Every entry carries a handle only the board assigns, a letter and a number such as T4, B2 or E7.
// The letter is T for a task, P for a project, A for an action, and for a note the upper-cased first of its type label.
// LoadConfig refuses type labels that do not begin with a letter, whose letter is T, P or A, or that share a first one.
// A new handle takes the lowest number that no entry holds and that has been free for a day, else one above handle_marks.
// handle_freed holds when each free number up to the mark became free; one with no time counts from the next write.
// A handle a promote, type change or merge replaces stays in former_handles and leads to its entry until given out again.
// A handle is not scope: the run lock and the revised date ignore it.
// Every Board and Store method that takes a selector takes a Handle beside a slug and a numeric id.
//
// # Priority, run settings and profile
//
// A note may carry a priority, high, normal or low; a task carries none.
// A write leaving a task with a priority is refused.
// Priority is part of an entry's scope, so the run lock refuses a change to it on a run-held note.
// An entry may carry run_settings, and a task may carry a profile.
// Neither is scope, so the run lock lets a run-held entry take a change to them.
// RewriteRunSettings rewrites every entry's run_settings in one write.
// It puts board.json back when its own step after the save fails.
// The lean_quotes field quotes from the body each change an entry on the profile lean asks for, a LeanQuote each.
// A write is refused that gives an entry that profile with no quotes of its own.
// So is one that leaves such an entry with a quote its body does not hold, or with touches that name no file.
// The quotes stay when the entry leaves the profile, and the replay merges them as a field without this check.
//
// # Slug rule
//
// ValidateEntrySlug is the length limit, file-name rule, root reservation and run rule every new slug passes.
// A note's slug and a rename target are new slugs too.
// The file-name rule refuses a path separator, a colon or "..", since the board joins slugs into the names of its files.
// The run rule is agentname.ValidateSlug: lower-case ASCII letters, digits and dashes, starting with a letter.
// A run names its branch, folder and agents by the slug.
// An entry stored under a slug the run rule refuses reads, takes writes and can be renamed, but starts no run.
// ValidateStoredSlug leaves the run rule out, for a slug that names an entry already on a board:
// a dossier, an entry of another hub, or an entry a replayed commit adds.
// A note stored under such a slug is refused its promotion until it is renamed.
// A board storing a slug from before the file-name rule takes a rename or removal of its entry.
// That rename or removal moves or removes no decision record.
// While that entry renders a file outside the board directory, every other write is refused before its save.
// Such a file comes from the body or the project overview of a slug with a ".." path segment.
// Config.ValidateSlug is how the board applies the pair slug rule to the task and project slugs a write makes.
// A write makes a slug when it adds a task or project, promotes a note, or renames an entry.
// A write that leaves an entry's slug and kind as they were is never judged,
// so a slug the pair slug rule refuses keeps taking writes, and a note is never judged by it.
// A refusal names the entry, the rule's own reason and a slug the rule admits.
//
// # Dates
//
// An entry carries two dates: created, when it was added, and revised, when its scope last changed.
// Each is in whole UTC seconds, and the write critical section stamps them from Config.Clock.
// Scope is what the run lock guards, so a status change revises nothing.
// A promote keeps the note's dates, and a merge gives the upserted entry the oldest created date among its entries.
// No view stores an age; FormatAge gives the age the README and `lym board list --text` show.
//
// # Unknown keys
//
// An entry's and the store's unknown keys are the board.json keys this binary does not declare.
// They are kept as raw JSON and written back after the known fields, in key order, on every write.
// This binary adds, changes or merges none, and a kept value is trusted exactly as far as an entry's body is.
//
// # Rename
//
// Rename changes one entry's slug in one write, and the entry keeps its id, its handle and every other field.
// Every other entry's depends_on, project and order name the new slug in place of the old one.
// The rename revises no entry, and a held task that depends on the renamed entry takes the rewrite.
// The renamed entry itself must not be held by a run, and a beam, which keeps its slug while it lives, is refused.
// An entry whose pair exists on this machine is refused naming `lym batten cancel <slug> --remove`.
// Body and brief text is never rewritten; the result names every entry whose body or brief still holds the old slug.
// The entry's decision record file moves with it: copied to the new name before the save, removed at the old one after.
// A stop between the two leaves an extra file no entry reads, never an entry without its record.
// A failed copy refuses the rename with nothing saved, and a failed removal is only logged.
package boardengine
