// renderdoc.go holds the package documentation's section on the rendered board files:
// what each shows, where its settings come from and the order of the entries.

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
package boardengine
