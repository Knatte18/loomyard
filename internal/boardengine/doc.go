// Package boardengine provides a one-shot, daemonless file-locked task tracker.
// Reads and writes go through a Board, or through package functions that take a board directory.
// Read is the one read for a caller that decides whether something can start:
// one load gives the entries, the owners, the waits, the goals and the parks,
// and a wait on another hub's entry is always judged by the board's record of it.
// ReadTasks gives the entries alone, and ReadOwners the owners alone.
// Anyone adds notes, the orchestrator curates.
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
// The board files and the listings name it by its hub's shortname and handle, such as `ten:T3`.
// They name it by its slug only while no read has found the entry.
// They mark it gone, or unread with the last handle seen while its hub's board does not read on this machine.
// The unread mark is a cache under the board's `.lym`.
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
// # Actions
//
// An action runs one script of the hub's action config in the prime, once the entries it waits on have landed.
// It has no run and lands no code, and it stands outside every project.
// It carries a slug, title, brief, body, `script`, depends_on, `holds`, a park and a status.
// A write giving it another field is refused.
// No write changes an entry's kind to or from action, and only an action carries a script or `holds`.
// Config.ActionScripts reads the configured scripts.
// A write that sets the script to a name they lack is refused, listing the names they hold.
// An action whose script has left the config still takes every other write.
// Only the operator and an orch create, change or remove an action.
//
// Its status is one plain word, or empty once it is released: draft, running, failed or done.
// A write by hand releases a draft or failed action, or makes a released one a draft again;
// running, failed and done belong to the run of the script.
// StartNextAction, RecordActionSuccess and SettleAction are that run's writes, made by lym itself in every session.
// A recorded success leaves the status running, so the action still holds what waits on it and the next action.
// The listings and the pages show such an action as done, and `lym board get` prints the stored status.
// NextAction names the action to start: released, under no park, with every dependency met and no other action running.
// The one released first goes first, though an action has no place in the release queue.
// A start stamps the run's id and the machine on the action, and a settling applies only while that id still stands.
// A run that ended before its script started leaves the action released, with its release stamps as they were.
// The settling then writes how many runs in a row lost their runner before the script.
// A start keeps that count, and a release of a draft or failed action clears it.
// An ended run stamps the commit the script ran at, when it settled and, when a step failed, why.
// The next release clears those facts, and a payload naming one is refused.
// The release of a failed action is its retry.
// A running action takes no status, no removal, no rename and no change of its script, depends_on or `holds`.
// A done one takes no change of those three fields.
// The board's own strip of a removed slug and its rewrite of a renamed one pass both locks.
// So does the move a merge makes of a running action's hold.
// On a direct write, so does the move a raddle filing makes of a wait onto the filed parts.
//
// A script configured with `operator_release` leaves the release of its actions to the operator.
// Every other session's release of one is refused.
// The start makes such an action a draft again unless the operator's stamp names its script.
// The operator's release stamps the script's name on the action as `operator_release`,
// and a release by any other session clears the stamp.
// ReleaseDeploy is the operator's release of a deploy for one confirmed commit.
// It also stamps that commit as `operator_release_commit`, and the script runs at no other.
// Every other release clears that commit, and so does whatever clears the stamp.
// The operator's own change of the script moves the stamp to the new name.
// Another session's change of a stamped action's script, depends_on or `holds` clears the stamp and makes it a draft.
// The board's own strips and rewrites of depends_on and `holds` keep the stamp.
// A payload naming the stamp or its commit is refused as an unknown field.
//
// A write that adds a wait on an entry inside an open beam is refused, naming the outermost open beam to wait on instead.
// So is a merge that moves a wait there.
// In the cycle check, an action that is not done also waits for every front task of the prime not done or abandoned.
// The rules on scripts, writers, releases, added waits and added holds run only on a direct write;
// the locks of a running and a done action hold in the replay too.
//
// `holds` names tasks that must not land before the action is done, and HoldingActions reads which actions hold a task.
// The hold stands from the write that names the task until the action is done or removed, or the slug is taken off.
// So it stands while the action is a draft, parked, waiting, running or failed.
// A write that adds a slug is refused when the script lacks `holds_landings`.
// So is one that adds a front task or a slug that is no open task.
// A slug already listed is not judged again, but a new script must have `holds_landings` while any is listed.
// Every strip and rewrite of depends_on treats `holds` alike, bar the moves a raddle filing and a merge make.
// A merge names the upserted entry in place of each removed open task, once, a running action's hold included.
// It is refused when the hold of an action the merge leaves would end so:
// when the upserted entry is no open task, or is a front task.
// In the cycle check a held open task waits for the action, and nothing else reads that edge, so no task's start waits.
// A replay refuses the removal of an entry that an action on origin's board still holds.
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
// The chore type label (ChoreType), handle letter C, is built in too, and "Chores" below says which notes carry it.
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
//
// # Owners
//
// Ownership sits on projects.
// The root project's owner is the board's prime_owner, and a beam project's owner is its owner_machine.
// A task, a grouping project and a note record no owner.
// Owners.OwnershipOf answers who may drive a slug's run:
// the owner it reads as, whether that is another machine, and what `lym adopt` takes to move it.
// It names the last only for a slug another machine owns.
// Owners.Effective resolves the effective owner alone: a beam project's recorded owner, else its parent's owner.
// A slug the board does not hold reads its parent's owner too, so it never reads as owned here for being unknown.
// An owner change is never a scope change, so the run lock lets a run-held entry take it.
// ParentBeam and Board.ParentBeamOf keep the empty slug for the prime, and every owner read and beam verb takes it so.
// The list view prints the prime as RootSubject, `root`, since an empty value reads as no beam.
//
// SetOwners is the only writer that records an owner or the prime owner.
// It pulls the board level with its upstream, writes one commit, and pushes it.
// Without Takeover, it leaves an entry whose effective owner is another machine untouched.
// The exception is an entry whose recorded owner Replace names, which it reports in OwnerWrite.Lost.
// A competing write origin already holds wins the replay of a rejected push.
// An origin that does not answer is ErrOwnerOriginUnreachable,
// and a push a held lock keeps deferring is refused naming `lym board sync`, bar a claim's.
// An upsert payload may carry owner_machine only as the entry's effective owner, which is dropped as a no-op;
// any other value is refused naming `lym adopt`.
// Board.EndBeam is the one other write of an owner: it clears the owner of a beam whose life ends with no landing.
// It does not wait for its push.
// The caller must already have refused a beam another machine owns.
//
// # Machine registry and holds
//
// board.json carries the top-level records `machines` and `holds`, which a load keeps and a save writes back.
// An unknown key inside an entry or a hold survives the rewrite.
// Only boardengine's setters write them, each with a synchronous push.
// Registry.ReadsAsHere is the one comparison of a recorded machine name with this machine.
// RegisterMachine pulls the board level with its upstream and runs Registry.Check before it writes and pushes one commit.
// A registration that already stands commits nothing and waits for no push, so it waits for no other write's push.
// It starts the board's pusher when the board is ahead of origin.
// Check refuses with a *RegistrationError naming the clashing machine and the way forward.
// EnsureIdentity is the one write of the machine id into the machine file, beside `lym machine name`.
//
// Only boardengine's hold setters and a registration that forgets a name write the holds.
// The registration rewrites the forgotten name in this machine's own holds to its current one.
// A hold of another machine stands, and a setter refuses with nothing written, bar an adopt that takes the hold over.
// A refusal is a *HoldRefusal naming the other machine, and the way forward.
// A subject done or off the board has landed and leaves its hold, which stands empty until a check or an adopt.
// A rejected push's replay refuses a commit whole over a hold another machine wrote.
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
// # README
//
// The root, the entries whose project is empty, is a project like the others.
// It renders with the handle `P0`, and RootProjectBrief gives it as one listing row with the slug RootSubject.
// Every write renders README.md, one board file per project, board-data.js and board.html.
// Every project, open or done, renders to project-<slug>.md beside it, and the root to project-root.md.
// The open actions, and the done ones with a failure, stand in README.md's own Actions section, in no project's file.
// A row names the action's script, what it waits for, what waits for it, its status and how its last run ended.
// Otherwise neither README.md nor a project's file lists a done entry, a done project included.
// An open project under a done one stands under the root in README.md.
// board-data.js and board.html keep the done entries, under a Done section, until a prune removes them.
// A done action stays under Actions there, and a prune keeps it for a week after it settled.
// The split is rendering only: every entry stays in the one store, and handles stay numbered across the hub.
// A render rewrites each board file in place, so an open VS Code markdown preview shows the new content.
// The Account column of each entry table holds the account a running task runs on, from the render's BeamModes.Accounts.
// It is the account number the task's worktree row on the rendering machine names.
// A change of that number is no board write, so SpawnRerender starts a detached render for it.
// It shows as `A [1]` with the hub letter that maps to the number now, and as `[1]` when no hub letter maps to it.
// An entry the modes lack, every entry but a task with a row there, shows none, and no entry shows its account setting.
// board.html shows the same account in each entry's head, from the view projection's account.
// An open plain project has no row, so its facts line names its own account.
// A project's facts line also names its lane when it has one.
// The heading of a goal project ends in its GoalView's mark, which says where the goal stands.
// Such a project's body holds the heading `## Goal`, or its goal is approved.
// The goal's text stands right under the heading with the count of the checks passed.
// The project's own file adds each check with its latest answer and what is used of the budget.
// It leaves the goal's section out of the body below.
// A goal form that cannot be read shows what is wrong with it instead, and the body stays whole.
// An open entry under a park, as Parks answers it, shows the park in its entry cell, and a project in its facts line:
// its own park as Parked with the reason, and its project's park as Parked by with a link to that project's board file.
// Its entry cell also leads the title with a `parked` code span, after the `draft` one of a parked draft.
//
// RenderToDisk reads the beam modes through the BeamModeReader its Outputs carry.
// Config.Outputs takes that reader from InstallBeamModeReader, and gets none where that was never called.
// With modes, the README's header carries a Settings section naming the machine the settings were read on.
// Its table has a row for each open beam and for the root.
// A row shows autonomy, the triage cadence and types, the pull-request setting, the window mode in force and max runs.
// It also shows the account, the tasks' account and the hub's max runs.
// The account is the orch's; the tasks' account is beam.task_account, else beam.account, with the place that set it.
// A hub settings table under it has a row each for the gate slots, the farm, the intake and the default recipe.
// The intake row shows beam.intake_interval_min and beam.triage_wait_h as the prime resolves them.
// It also shows whether intake runs on its own.
// Intake runs on its own where the settlement table lets lym take the intake at the root's autonomy level.
// It has a row too for each recipe's default run profile.
// The farm row says where tier runs go: off while gate.farm.enabled is false, else the root's beam.gate_host.
// It shows the place that set the value, as the beams' table does.
// A re-login row names each of the hub's accounts on the machine with the time left until its login runs out.
// An account whose login end is not known reads as not known.
// The README is pushed to the Bolt remote, which may be public,
// so the table holds no farm address and no account usage, and the re-login row alone names the machine's accounts.
// In the beams' table, the hub's max runs is the same in every row, as a code span with no source.
// A value that did not read costs its own cell, and an unread hub's max runs costs that cell in every row.
// The own settings of an open beam the reader leaves out read as not read on this machine,
// and a beam whose worktree is elsewhere is one such beam.
// An open beam's section in any board file carries a mode line naming its parent branch.
// The line also links the beam's recorded pull request.
// The link is the one the landing record names, so GitHub may already have closed or merged that pull request.
// The file header of the root and of each open beam carries that mode line led by the project's own settings.
// A BeamMode setting is bold when the project sets it itself.
// Otherwise it is italic with the place it inherits from: a project, P0, a default or this machine's config.
// P0's own value of a per-task setting is the hub's, and a default is the template's or the hub's default beam.max_runs.
// A failed read renders the board with no Settings section and no mode line, and logs a warning.
// The modes also carry the root's autonomy reading and the key names the autonomy table renders with.
// With those keys, every render writes AutonomyPageFile, `AUTONOMY.md`, holding the root's resolved autonomy table,
// and the root's Autonomy cell in the README's Settings table links it.
// The page lists each override read as unset and each place that did not read, with its way forward.
// An override set under `beam.autonomy_cells` in the prime shows at the render a write of that key causes,
// and a hand edit of the file shows at the next board write.
// A replayed push of the page names no entry change.
// board-data.js is the board's view projection as `window.BOARD = <JSON>;`.
// An entry in it also carries its priority, profile, dependencies, front flag and parent beam.
// It also carries the park it stands under and whose park it is.
// An entry in the Running section also carries where its run stands.
// A project also carries its owner, creation time, beam flag, lane, the park it stands under and its GoalView.
// Each entry in it carries a revision, the SHA-256 of its stored encoding, the same one Board.View gives.
//
// ComputeLayers names each task's section, and the same name is the layer field of `lym board list`:
// Running, Ready, the dependency layers A, B and on, Independent, or Draft.
// A task a run holds, by RunHolds, goes under Running and in no layer.
// An open draft task a run does not hold goes under Draft, and nothing starts it until it is released.
// Ready holds the open, released tasks with no open dependency.
// A dependency on a running task counts, so a task waiting on a run is not Ready.
// A dependency on a project that is not done weighs as one on its deepest open landing member.
// An open project is in none of the task layers; ComputeLayers puts it in its own Project layer.
// So is an open action, in the Action layer; a dependency on it weighs as one on a task that waits as the action does.
// RenderOrder is the order of every section, and `lym board list` and `find` follow it.
// A pipe in a cell is escaped and a line break becomes a space, so an entry is always one row.
//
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
// # Run lock
//
// A run holds a board entry while the entry's status has the run-status form "<state> · <producer>".
// RunStatus composes that form and IsRunStatus recognizes it.
// RunStatusShowing composes the same form with a display-only detail after the producer:
// "<state> · <producer> · <detail>", which RunStatusProducer leaves out of the producer.
// Before the save, the write critical section refuses any write whose net change on a held entry removes it.
// The same refusal applies to a net change that touches a field other than status.
// The net change is that of the whole write,
// so a batch or merge that clears the status early and then edits the entry is still refused, and nothing reaches disk.
// A status-only net change passes, bar one to draft: the run would go on under it.
// That refusal is a *RunDraftError, which matches ErrRunLocked and names the pause and the cancel.
// It covers every entry with a run status and every entry Config.RunUnfinished reports a run for,
// so a status cleared or replaced by another word does not lift it.
// It leaves out the draft lym itself writes as it ends a run.
// A run agent's change of a run status to anything but done is refused too, as "Run agents file notes, never tasks" says:
// with the status gone, the agent's next write could change the scope its run is judged against.
// ClaimRunStart is how a start takes its entry: it leaves a draft task alone, so a draft set before the claim stands.
// The discussed flag is no scope either, and only StoreDecisionRecord writes it.
// The plan-ahead mark, ahead_of, is no scope, as run_settings and profile are not.
// MakeSketch's change, ending a Discussion-only run, passes, and so does MakeDossier's, which replaces the body too.
// Prune passes, since a held entry's dependency on a done entry that the same write removes is not a change.
// The refusal of a scope change is a *RunLockedError that matches ErrRunLocked through errors.Is.
// An abandoned run is ended with `lym batten cancel <slug>` from the prime.
//
// A run's plan-ahead mark is the ahead_of list: the slugs of the dependencies whose plan the run plans or parks ahead of.
// Only SetAheadOf writes it, committed and pushed before it returns, as a landing's done mark is.
// It stores the list sorted and without duplicates, and writes nothing when the entry already holds it.
// It is a run fact like the status: any write that leaves the entry with no run status clears it.
// The replay merges it as a field, and an upsert payload naming it is refused as an unknown field.
// The board files show it beside the status as "plans ahead of" the slugs.
// They show "parked ahead of" while the status names AheadAwaitRow or DependencyAwaitRow as its producer.
//
// # The landing hold
//
// Whether an entry is held and whether its run is in flight are two questions with two readers.
// `RunHolds` answers the first, and `IsRunStatus` the second.
// They differ for a beam project whose pawl run stands at a row before Finalize.
// That project is in flight and holds nothing.
// Such a beam project refuses only its removal and a change of `project`, `kind`, `recipe` or `beam`.
// The refusal is a *BeamRunLockedError that matches ErrRunLocked.
// `ProjectRecordHeld` is true once the pawl run stands past Preflight.
// The body then takes an edit from the operator or an orch alone.
// Such an edit corrects its wording and never reaches the record;
// the upsert reports so in its record warning, naming `lym loom decision add <slug>` for a change of scope.
// A body edit from any other session is refused with a *ProjectRecordLockedError that matches ErrRunLocked.
// It names `lym loom decision add <slug>` and the operator or an orch as the writer of a wording correction.
// A replayed commit names no writer.
// Onto an entry that holds its project record, its body change passes only when the commit's parent held the record too.
// From Finalize on the full run lock applies.
//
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
// # Goal and budget
//
// A project's body may state a goal under `## Goal` and its checks under `## Checks`, which ParseGoal alone reads.
// The `budget` field holds the limits it is worked under: hours since the approval, runs started and evaluations.
// The `end_pull_request` field makes a beam project land only once the operator approves its pull request.
// ApproveGoal records the operator's approval as `goal_approved`, and WithdrawGoal takes it back.
// Both take only a board with no strand name, the operator's.
// The approval holds in `goal_level` the level the operator has the project worked at,
// and an approval from before that field reads as auto.
// ApproveInterviewedGoal is the one other way to an approval, open to every session.
// It writes the goal, the checks and the budget of a decision record to the project.
// It approves them at the level the record states in the same write,
// and its caller answers for the operator having approved that record.
// While `goal_approved` is set,
// the write critical section guards the goal, the checks, the budget and `end_pull_request`:
// it refuses every other session a change to them, and the removal of a project that is not done.
// The rest of the body takes any edit.
// The operator's own change keeps the approval.
// AcceptCheck records in `goal_accepted` a should that is good enough, with its reason and the agent that agreed.
// A check the operator then changes or removes is accepted no longer.
//
// A task that carries `evaluation` tries the result against the checks.
// FileEvaluation files and releases it once Goals.RoundOf says one is due:
// no work under the project waits to be done, abandoned work aside, and something is new since the last evaluation.
// A run started since that one was filed is new, and so is a done step the goal waited for.
// So is the start of the polish round.
// A parked project is due none, and neither is one that waits for the operator.
// RecordEvaluation takes its answers into `goal_evaluations`, from that task's own run alone, one per check:
// passed, failed or not tried, with the evidence.
// Each answer keeps the check as it read then, and counts only while the goal states it so.
// StandingOf settles from the answers whether the goal is reached and whether the work has stalled.
// The write or replay that is first to meet every check since the approval starts the polish round.
// The round is kept in `goal_polish`, and it marks as needed each open bug and enhancement note that can wait.
// It leaves out a note with a `triage_skip` reason or `outsider_text`.
// It leaves out a note parked on its own or by a project under the goal's; a park higher up leaves none out.
// It also leaves out one whose `depends_on` names an open note that is neither taken nor both needed and unparked.
// Where it took a note, the goal is reached only after an evaluation of every check filed since.
// That evaluation never counts as one without progress.
// Each approval has one round, one that found no note included, so a note filed later stays one that can wait.
// A beam's goal whose checks are all met is reached only once its parent branch has been brought in.
// RecordGoalParentIn names in `goal_parent_in` the evaluation whose branch held the parent already.
// Else one merge task runs after the evaluation that met every check, and the next one tries the musts again.
// A merge counts only once its task is done, which marks its start in `goal_runs` as landed.
// A parent that moves again after that keeps no goal from being reached.
// It also marks each check that passed before and now fails, and each must that failed twice in a row.
// An evaluation after the first that moved no check from failed to passed shows no progress.
// The work has stalled once as many in a row as the budget's `evaluations_without_progress` show none, 2 when unset.
// UsedUpLimits names a stall beside the budget's limits, so it stops the work as they do.
// A new approval or a higher limit ends it.
//
// A note's `goal_need` marks it as needed for the goal, or as one that can wait.
// The write critical section refuses a task made of one that can wait until the goal is reached.
// Only the operator's session passes before then.
//
// Goals.OperatorSteps names the open operator's steps an approved goal waits for, and each holds the whole project.
// One marked as one that can wait holds nothing, and neither does one that waits on another entry itself.
// `goal_idle` holds the stretches in which nothing could work, and the budget's hours leave them out.
// RecordGoalIdle writes them, and NextGoalIdle settles them from one reading.
// The write that marks the project done opens one too, and the write that reopens it ends that one,
// so the hours of a done project stay what they were when it was done.
// A done project with no open stretch ended before the board kept such an end,
// and its hours count up to its last start or evaluation.
// The first start or reopening after that records that time as the end.
// LimitsReachedAtEnd names the limits a done project had reached, leaving out the runs started after its recorded end.
//
// Goals answers which approved goal an entry stands under:
// that of the nearest project above it that has one and is not done.
// A budget covers more: every project above a task with an approved goal, done or not, holds and counts its starts.
// ClaimRunStart adds each start to the `goal_runs` of every such project.
// The start is marked when the task carries `evaluation`, and an evaluation counts as a run too.
// It judges each of those projects under the same hold of the write lock,
// so no number of starts at once passes a limit.
// It refuses a start past a limit, or in a project that waits for the operator, with a *GoalHoldError.
// A front task is neither counted nor refused, since a running task may need it to land.
// The replay joins the `goal_runs` two machines wrote, their `goal_evaluations` and their `goal_idle`.
// The other machine, unaware that a project is done, may close its end stretch or open a later one.
// The merged project keeps the end of its hours.
// It refuses a change that would leave an approval over other facts than those it was given over:
// the goal, the budget and `end_pull_request`.
// It drops an acceptance whose check reads differently from the one it was made against.
// A write that names none of these facts leaves them as they stood, a merge included.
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
// # Chores
//
// A note whose recur field names a period, daily, weekly or monthly, is a chore, and carries the chore type label.
// The board sets that label itself, in place of the type label a write gives the note, and keeps that type as recur_type.
// A load does the same to a stored note with recur, and the next write stores it.
// A note that loses its recur gets that type label back.
// A write that gives the chore label to an entry with no recur is refused.
//
// Board.FileRecurring files one task from a chore for the period that holds when it is called, read in UTC.
// A week is an ISO week, and a period no call fell in gets no task.
// A chore whose recur_at names a day and clock time files at that time instead, `06:00`, `Monday 06:00` or `15 06:00`.
// Its time and its period are read in the location of the time the caller gives, the local one of the prime's machine.
// A day the month lacks is its last day.
// The first call at or after the last such time files its task, however late,
// and the times before that one which no call followed get none.
// recur_set is when recur or recur_at last changed, and a time before it files nothing.
// A period files one task at most, so a change of recur or recur_at waits for the next period without one.
//
// The task's slug is the note's, a hashed fitting form of an unfit one, with a period's key such as `-2026w51` appended.
// It takes the note's title, brief, body, recipe, motif_reason and outsider mark.
// Its labels are the note's with recur_type in place of the chore type, and its chore field names the note.
// It takes the note's run_settings, profile, account, dossiers, followup_off and project too, bar a project that is done.
// The one write that files it releases it and stamps the period's key on the note as recur_filed.
// It stamps the time as recur_filed_at too.
// Recurrence is the line and the next filing every listing shows of a chore.
// A note that is done or under a park files nothing,
// and a period whose slug the board already holds is stamped with no task filed.
// A write refuses recur on any entry but a note, on a Sketch, a period of another name, a recur_at of another form,
// and a note whose slug leaves no room within MaxSlugLength for the longest key, a rename to such a slug included.
// A recurring note releases tasks with no further act.
// Only the operator or an orch therefore sets recur or recur_at, or reopens a done recurring note.
// The same holds for a change to its period or a filed field.
// Any session clears recur.
// Every other recur key but recur_at is output only, all are cleared with recur, and the replay merges each as a field.
//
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
// A run of a discussed entry reads its stored record and never its body,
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
// The way forward is to name the package or the one test whose run counts as the proof,
// or to move the call into the steps the operator or the hub orch takes.
// The hardener exemption does not apply to such a call.
// Each of the two kinds is judged on its own, so a task that warned of one still warns when it newly names the other.
//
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
// The run claim, the owner write, a landing's `done`, the plan-ahead mark and the machine registry and hold writes
// are exceptions to the background push.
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
// weft:main has no corresponding warp branch,
// so its commits carry no Warp-SHA trailer.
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
// Origin's side is kept and the local value is reported lost when origin removed the entry,
// or when both sides changed the same field or design file since the merge base.
// A change a check refuses is reported refused, and so is a later change depending on an entry a refused change added.
// A commit whose holds differ from its parent's is refused whole when origin gained a hold of another machine.
// The replay takes neither the board lock nor the push lock, spawns no sync, and writes nothing when no change survives.
package boardengine
