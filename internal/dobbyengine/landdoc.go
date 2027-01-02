// landdoc.go holds the package documentation's sections on landings and what follows one.
// They cover the leftover pairs, the landing step and notice, the description rewrite and the done-run clear.
// The landing notice's section also holds the per-task settings.

// The leftover pairs:
//
//   - A listed run's pair on disk is left over, by kind, when no pass of it is in flight,
//     its driver lock is free and no cancel is under way, and its run is handed over, landed,
//     cancelled without the cancel keeping it, ended on the board, or a review halted at a row.
//     A paused run whose work reached its parent is not left over, since its Land is unfinished.
//     The teardown keeps a halted review's pair while its branch or pull request stands,
//     so the pair goes once both are gone, unless the operator resumes or cancels the run first.
//   - An orphan pair is one that no board entry or batten record names.
//     A worktree Claude Code made for a subagent, under a `.claude/worktrees/` directory, is no pair and never an orphan.
//     Only the prime's dobby reads them.
//     It is idle since the latest of first sight, last commit and last reading that found a process of its slug alive.
//     Once idle for half of OrphanGrace it is noticed, all pairs due at one reading sharing one notice, a line for each.
//     It is left over once it has stood idle for the whole of OrphanGrace and half of it has passed since its notice.
//     A failed notice is posted again at the next probe tick, and no pair is left over before a notice of it.
//     The record of orphan pairs keeps these times across a restart.
//   - Each tick hands every leftover pair whose wait ran out to one call of Deps.TearDownLeftovers,
//     with a retry wait that doubles up to an hour after each failure.
//     A pair the teardown keeps on purpose, reported by a PairKeptError with its reason, waits as a failed one does.
//     One in flight holds the binary check until it ends or, past the limit of a pass, is given up for a re-exec.
//   - The pair of a cancelled run whose cancel kept it stays, and each fresh start posts one notice naming it.
//
// The landing step:
//
//   - Each tick reads Deps.CanLand for the dobby's own beam, none for the prime,
//     and for each root-driven beam whose tasks it drives, which Deps.DrivenBeams lists:
//     the beam is flagged ready, or its recorded pull request is merged into its parent branch with every beam commit,
//     and nothing works under it.
//     A nil CanLand takes no step.
//   - A passing reading with no closed episode asks for the landing through Deps.Land,
//     which writes the land request the beam's pawl run consumes.
//     The own beam's episode is kept in State.Land and each driven beam's in State.DrivenLands.
//     A refusal or a failed post leaves the episode open, so the next tick acts again.
//     A reading that does not pass clears the episode.
//   - A reading that awaits the operator's review of the beam's pull request asks for no landing.
//     It posts one notice naming the pull request and `lym beam land <slug>`, and the episode stays open,
//     so the landing is asked once a later reading passes.
//   - A passing reading whose parent another machine owns asks for no landing.
//     It posts one notice naming the owner and `lym adopt <subject>`, and the episode stays open,
//     so the landing is asked once a reading passes with no owner, as after that adopt.
//   - While Deps.BeamReady reads true, the start step starts no task of the worktree,
//     and each open member of the beam gets one notice naming `lym batten cancel <member> --remove`.
//     A nil BeamReady holds nothing.
//
// The landing notice:
//
//   - `beam.pull_request`, `beam.land_notice`, `beam.autonomy`, `beam.run_watch`, `beam.window_placement`,
//     `beam.plan_ahead` and `beam.gate_host` are per-task settings, read only through LookupPullRequest,
//     LookupLandNotice, LookupAutonomy, LookupRunWatch, LookupPlanAhead, LookupGateHost and LookupWithSource.
//     LookupWithSource also names the place of the chain that set the value, or TemplateSource.
//     GateHostOverrides reads one place's own `beam.gate_host`, for each place it is handed.
//     The chain's places run up the board's project links, nearest first; the first to set the key wins, else the template.
//     A board entry's place reads its worktree's own files on this machine, then its run_settings' beam key.
//     For `beam.window_placement` it reads only its run_settings, since its worktree's files are its parent's at the fork.
//     A beam's place reads its worktree's own files; a beam not on this machine is passed over.
//     The prime's place reads the hub's beam.yaml in the board dir, the prime's tracked config, and the prime's local file.
//     A beam at the head marked for an end pull request lands by review whatever is set; its tasks read their places.
//   - `beam.autonomy_cells` is no per-task setting: LookupAutonomyCells resolves it per cell, nearest place first.
//     It reads only the tracked beam.yaml of each beam place on this machine and the prime's Bolt file,
//     never a board entry's place, a local file or a run_settings value.
//     A beam not on this machine, a parent the ParentOf walk left out (TaskSettingChain.AbsentParents)
//     and a file that does not read are unread places, which AutonomyCells.Reading hands to the settlement table.
//   - `beam.triage_cadence`, `beam.triage_types`, `beam.triage_quiet_min`, `beam.triage_batch_min`
//     and `beam.triage_batch_count` are per-task settings read through LookupTriage, or LookupWithSource for one key.
//     The cadence takes immediate, batch or off, and the types a comma-separated text naming at least one label.
//     The quiet and batch minutes take a whole number of at least 1, and the batch count one of at least 0.
//     `beam.triage_wait_h` stays worktree-wide: each dobby reads its own worktree's value, and the orch its own.
//   - `beam.account` and `beam.task_account` are per-task settings read only through LookupAccount,
//     LookupTaskAccount, LookupOrchAccount and LookupWithSource.
//     Each takes `auto` or a letter A to Z; an older build's `default` reads as `auto`.
//     Its account number from 1 to 26 is answered in plain decimal and reads as the letter at that position,
//     while a larger number is refused.
//     `beam.task_account` also takes "", which sets nothing.
//   - A task's account is its worktree's pin on this machine, which the caller tells as the chain's Pin.
//     Failing that it is, nearest place first, a board entry's account field,
//     or the prime's or a beam's `beam.task_account`, else that place's `beam.account`.
//     An orch's account, the prime's or a beam's, is its own `beam.account`, else the nearest place above's;
//     `beam.task_account` never reaches an orch.
//     A board entry's worktree files never set either key.
//     A beam not on this machine stops either lookup with an AccountBeamAbsentError naming the beam and the ways forward.
//     Each lookup also names the place that set the value: the pin, a file, a board entry, or the template.
//   - LookupAutonomy answers an AutonomyLevel: off or on. An older build's halts and full read as off and on everywhere.
//     Its unattended, false and true are refused, naming the level to write in their place.
//     ReinterpretAutonomyOffOn and ReinterpretProfileAutonomyOffOn carry a hub's files to the current names,
//     RenameRunSettingsValues the board entries, RenameWorktreeValues a worktree's own beam.yaml,
//     and CarryAutonomyLevels the local layers.
//     ReinterpretAutonomyOffOn and RenameWorktreeValues also fold the beam.autonomy_cells entries:
//     they rename halts and full cells, and drop those of removed rows and of verdicts their cells no longer allow.
//     The reinterpretation marker of AutonomyOffOnReinterpretationID beside a beam.yaml says its cells use the current names.
//     In a file without it that still holds a retired beam.autonomy value or an earlier level name,
//     an off cell is one of an earlier level off that is gone, and it is ignored and dropped.
//     RenameWorktreeValues drops it in the call that renames that file's beam.autonomy.
//     ReinterpretAutonomyOffOn, which renames halts and full alone,
//     drops an off cell only from a file that still holds one of the two.
//     A file without the marker that holds neither reads as current.
//     A rewrite cut off before its marker can so be made again.
//     Every path that checks the key takes the two levels alike and refuses any other value, naming them.
//   - A tick reads Deps.LandNotice for each run it reads again ahead of its Land row; any other keeps its reading.
//     A failed read keeps the last reading and is logged once per episode; a nil LandNotice reads every run as off.
//   - A run seen past its Land row that dobby remembered ahead of it with `beam.land_notice` on owes one line
//     through Deps.Notice to the nearest live orch.
//     A run whose `beam.land_notice` read off owes none.
//   - A remembered motif run that landed owes one line saying its entry is now a Sketch, which runs only once promoted,
//     and a remembered run that left its entry a dossier owes one saying so, since the operator judges it.
//     Either line goes whatever `beam.land_notice` reads, and replaces the landed line.
//   - A remembered run whose landing changed no code path on its parent branch owes its landing line
//     whatever `beam.land_notice` reads, since none of its work landed.
//     The line names the run's committed change description in the run's records and the verb that restores it.
//   - A landed line asks the orch for nothing: a member landing under a recorded pull request gets the description rewrite.
//   - An owed line stays in the state record and is posted every tick until a post succeeds.
//   - A landing line whose delivery reads batched is recorded as a batched landing event and not posted.
//     Its memory is dropped only once that append succeeded; a failed one posts the line at once.
//     A Sketch or dossier line, the line of an empty landing and the line of a run that ended without landing are hand-backs,
//     so each always goes at once.
//   - A run first seen past its Land row gets no line, and a done board entry owes none by itself.
//
// The description rewrite:
//
//   - A beam's dobby whose Deps.BeamDescribe.Record is set records each landing into its own beam as one to describe.
//     Deps.RunParent names the beam a run landed into.
//     A root-driven beam runs no dobby of its own, so the dobby that drives its tasks rewrites its description.
//     With Deps.DrivenDescribe set, that dobby records each landing into a beam Deps.DrivenBeams lists as one to describe,
//     and keeps the beam's landings and agent in State.DrivenDescribes.
//     It drops the record of a beam it no longer drives.
//     While the beams it drives do not read, it counts no fresh landing, for the board tidy either, until they read.
//     A landing that waits on a board-tidy agent in flight is described once the tidy settles.
//   - While the beam's pull request read finds one recorded,
//     Deps.PullRequestRecorded for the own beam and the beam's DrivenDescribeDeps.PullRequestRecorded for a driven one,
//     dobby spawns the describer agent over the landings to describe, unless one is in flight.
//     The agent rewrites the beam's description whole.
//     It reads the recorded one, the beam's commits and every member pull request.
//     Its one output is a draft under the beam's `.lym/beam/describe/`, named by its UTC timestamp.
//   - Landings counted while no pull request is recorded are dropped;
//     an unreadable landing record keeps them until it reads, logged once per episode.
//   - Once the draft passes the beam's Findings seam,
//     Deps.BeamDescribe.Findings for the own beam and DrivenDescribeDeps.Describe.Findings for a driven one,
//     dobby ends the agent.
//     It records the draft through the beam's Record seam,
//     which replaces the beam's description, commits it and updates the pull request.
//   - A spawn that fails, a record that fails, and an agent with no passing draft by its timeout
//     leave the recorded description standing.
//     Dobby posts one line to the nearest live orch naming why, and the next member landing rewrites the description again.
//     A record that committed the description but not the pull request update posts the way forward `lym beam pr update`.
//   - An error of the description step is logged once per episode and holds no other step of the tick.
//   - The prime's dobby rewrites no description of its own, only those of the root-driven beams it drives.
//
// The done-run clear:
//
//   - Each tick with no anchor change standing removes the records, scratch and task branch of each listed run
//     whose batten status reads done, through Deps.ClearDoneRun,
//     so a finished run never refuses a later start under its slug.
//   - A run is cleared only when no pass of it is in flight, its driver lock is free, its pair is gone,
//     and none of its landing notice, its board-tidy count and a watch line is still owed.
//     A run whose watch entry holds no level waits too, as does every run on a tick whose watch step failed to record.
//     The clear drops the run's watch entry.
//   - A failed clear is logged once per episode and never fails the tick.
package dobbyengine
