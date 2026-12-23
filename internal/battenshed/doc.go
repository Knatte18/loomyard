// Package battenshed owns the task-worktree batten producers.
// The producers create the task worktree and seed its own inner run.
// They run that run inside the worktree to a terminal state, land it into the prime, and tear the pair down.
// Any producer list may name them by reference.
// The package also declares batten's config module, batten.yaml (config.go).
//
// Told-geometry tier: this package takes every absolute path it operates on from its caller,
// and it has no direct production import of internal/lymcwd, per PATTERN-cwd-resolution.
// Its seam_enforcement_test.go enforces that membership mechanically.
//
// This package describes one repository throughout.
// It is not in the Fabric Vocabulary Invariant's owner set.
// None of its identifiers, string literals, or comments may name either fabric-internal side;
// write "the task worktree" and "the pair" instead.
//
// A batten run is one pass after another:
// "lym batten run <slug>" runs one pass and exits.
// The run's parent worktree's dobby starts it, or an operator by hand in a terminal.
// A second batten for the slug is refused by the run's own driver lock inside the pass.
// The lifecycle steps through the Go driver,
// so an unexpected stop meets the driver's rule table and a cold tackler before the orch.
//
// Worktree-Create claims the entry and skips a complete pair.
// A beam member's Worktree-Create refuses while its beam's run holds the member's entry,
// and the refused member keeps its claim, so it stays an open member that stops the beam's landing.
//
// A resume, "lym batten run" over an existing status file, first runs the origin reconcile of the slug's run scope.
// It refuses an entry origin ended, a stopped entry, and an entry another machine owns.
// Each refusal names the way forward (a raddle run standing at Raddle-File is the exception and resumes).
// An active entry resumes, and so does an unreachable origin, with a Warn;
// then the resume reads the local board, refuses a task it shows owned elsewhere, and writes no owner.
// A resume at Worktree-Teardown whose task worktree is gone runs no reconcile.
// A fresh start runs no reconcile: it pulls the board, which needs origin.
// It refuses a task another machine owns before anything is seeded or claimed.
//
// Between Seed-Child and Run-Shed, the Command rows run one shell command each:
// Open-Window, Seed-IDE and Open-IDE.
// Each runs only when its setting (batten.open_window, batten.seed_ide, batten.open_ide) is on, and is Done either way;
// a failed command only warns.
// The settings are read from the pair's own config stack, so a task's run_settings sets them per task.
// batten.open_window reads as off for a root-driven beam's own run, since nobody works in that beam's session.
// Close-Window is a Command row too, between Run-Shed and Land, run only when batten.close_window is on.
// Its default command, `lym reed detach`, detaches every client of the task worktree's reed session,
// so the task's window closes once the task's own run is done, while Land still runs.
// No row closes an IDE window, since VS Code's command line offers no way to close one.
// The Command rows' command keys are read from two layers only: the template and the board default layer.
// They are batten.open_window_command, batten.seed_ide_command, batten.open_ide_command and batten.close_window_command.
// Another layer's value is ignored with a warning.
// A command may hold the placeholders {lym}, {slug}, {task_dir} and {title}.
// A run resumed past Open-Window runs that command again when batten.open_window is on and no client is attached.
// It does not while batten.close_window is on and the run stands at Close-Window or a later row;
// a goto back to Run-Shed or earlier opens the window again.
//
// The InnerRun row checks its child once per Call and never waits inside one:
// a Call is one pass, which the scheduling dobby runs again and again.
// A running child is checked without a time limit.
// It is bounded by "lym batten pause" (honoured at the next pass), cancellation and the notices.
// A running child whose driver is dead and whose status file does not change yields on every pass;
// the dobby's driver-dead notice is the only signal.
// A running child whose spawn this batten process has not confirmed is spawned again.
// It is not respawned when its reed state holds a live driver strand or its run lock or Go driver lock is held.
// A spawn whose driver is alive but late to its driver lock is no failure:
// the row yields and adopts that driver on a later pass once it holds the lock.
// The InnerRun row also reads the hub's pause record through the Pause seam.
// While it covers the slug, the row spawns, resumes and revives nothing.
// RespawnCapReached reads the respawn count for a reader outside the row.
// HaltQuiet reads for such a reader whether a blocked or failed child's pass has work yet.
// It has none once a pass saw the halt, spent its revive and sent its notices.
// It has work again once the halt's binary or resume re-step is due, or a failed resume stop is written again.
// A revive spent by finding no driver strand is unspent again by a driver record written after that finding.
// DriverRecords names those records: the beat the child's `--until-stop` waiter rewrites,
// and the run files the hooks of an llm driver session write as that session works.
// DriverLive reads them, spawning no process.
// A fresh one tells that the driver ran its waiter, or worked in its session, within shedverbs.DriverBeatStale.
//
// The InnerRun row notifies through the injected Notify seam (notice.go).
// A notice is one line, sent once per episode and informational: a delivery failure is only warned about.
// A halt, an awaiting hand-off and an owner change each send one.
// The dobby that drives the run, never the row, sends a running child's notices.
// A done child sends none.
// A parked stop's notice waits for the driver's stop report.
// That way the orch is not told "report none yet" for a stop the arbiter or tackler may settle.
// StopHold is the rule by which a notice of an arbiter-eligible stop waits for the arbiter,
// and the dobby's run watch holds its line about such a stop by the same rule.
// The run watch times the stop by the episode StopEpisode reads.
// Every wait is bounded, no delay loses a notice, and a batten restart never repeats a posted one.
//
// A child that halts (blocked, paused or failed) is a budget-exempt wait, not a failure of the Run-Shed row:
// batten never spawns or resumes a halted child, bar the binary and resume re-steps below.
// The reason names the child's state, error and producer and gives the resume command ("lym loom resume").
// A halted or awaiting child whose driver strand is dead has its pair's strands revived once per halt,
// and the operator's resume then wakes the driver.
// A run halted at Finalize gets the same notice and no goto: the recipe's own rows fix those failures.
// A halted go child is also re-stepped once per halt and per lym build (innerrun_binaryrestep.go),
// so a fix deployed after a Go driver handed back lands without a parent turn.
// A landing halt marked by `InnerRunDeps.HandBack`, and an escalate halt the arbiter judges first, are not re-stepped.
// A failed child whose loop lym ended for the run's next driver, as a beam stop does, is re-stepped once per stop.
// A caller outside a Go driver that reported the dead loop first left no driver to re-step it (innerrun_resumestop.go).
// `InnerRunDeps.ResumeStop` marks such a status.
// The re-step waits while the child's run lock or driver lock is held.
// It goes before the revive, since the bootstrap starts a fresh driver or resumes a parked one.
//
// Seed-Child writes the task worktree's local config layer from the board task's run settings.
// The settings are laid key by key over the profile block of the recipe the row resolved (see `internal/runprofile`).
// It rewrites, on every Call, the whole local file it made for each module the entry's settings name,
// so a key set in such a file after an earlier Call is lost.
// A named module's file that another writer made keeps that writer's keys, on every Call:
// the settings add only the keys it lacks, and an open map or whole entry it holds stays whole.
// The row records the keys it added there, so a later Call replaces them, or drops them with the module's settings.
// It removes the file of a module an earlier Call made that the settings no longer name.
// A local file it did not make is never removed.
// An unknown profile, a profile with no block for the recipe, or a key that fails validation stands the row Stuck.
// So does another writer's file that does not validate with the settings laid under it.
// The reason names the way forward: correct the task's `profile` or `run_settings`, then "lym batten run <slug>".
//
// Seed-Child and the InnerRun row also keep the batten-watched marker of the task worktree's run (MarkWatched).
// It holds this batten's pid while its notices have a destination that is also the child driver's parent.
// A driver launched watched keeps the silent rule.
// The run's stops stay unannounced until a batten runs again and sends the notices not yet sent.
//
// With deps.ParentLock wired, every probe pass releases the parent lock record of the child's run.
// It does so once every agent of its owner has been idle for the idle bound.
// Batten releases only a record naming its own child's run.
//
// With deps.OwnerCheck wired, the check also re-checks the run's owner (innerrun_owner.go).
// A verdict of another machine records that owner and releases the parent lock record.
// It also sends one notice naming the owner and "lym adopt <subject>", and holds every spawn while the owner stands.
// A Finalize already past its parent-side merge keeps its record and finishes its landing;
// FinalizePastMerge is that decision, for a caller outside the wait.
// A spawn on an existing run reads a ChildOwnedElsewhereError as that verdict.
//
// A running child parked at a dependency wait row has no driver, so the row tries to spawn one,
// and the child's bootstrap refuses the parked run with ErrChildParked.
// The row yields on that refusal, as on a driver still starting: the park is no failure of the row,
// and the dobby that drives the run resumes it once its dependencies land.
// The refused spawns count toward the respawn cap, so a long park spawns no more than the cap allows.
// Past the cap, the row's wait reason no longer names the park.
//
// A driver that finishes normally leaves its strand and its run directory behind, by design.
// Only the whole-worktree teardown row cleans up, by removing the worktree they live in.
// The done arm waits for the driver strand up to the driver-exit grace window;
// a driver alive past it is ended by the teardown's session shutdown and recorded as an abandoned session.
//
// Worktree-Teardown has two halves, session shutdown and worktree removal,
// which call the pair-teardown composite (internal/pairteardown) as its EndSession and RemovePair phases.
// The push first removes the bench pairs the run's darn writer made, so none outlives the run.
// That removal holds no prime lock.
// A pair of which nothing remains is the done post-condition for both halves.
// The row pushes nothing itself: between two holds of the prime lock it hands the pair's push on, with no lock held.
// The second hold removes the pair if it reads level once, and otherwise ends the row Done with the pair standing,
// so the row waits on no network and never loops.
// With git or pushes off nothing of the pair is pushed, and the pair is removed without that read.
// The bench pairs' archive tags are pushed whatever those switches say.
//
// Every producer that holds the hub's prime lock waits for a contended lock instead of halting on the first try.
// It returns Stuck only when the bound is spent (primelockwait.go).
// Worktree-Create hands its create closure a HoldPrimeLock.
// Runs creating different pairs thereby overlap on everything but these steps:
// those that read the prime's tree or write the hub's worktree registry.
// Worktree-Create halts blocked at its own row when the create closure returns a PreconditionError.
// No bounce budget is spent, since no tackler can settle the precondition,
// and the Go driver hands such a halt back.
// battenshed never imports fabric, so the closure alone builds the error.
//
// The Land row lands a child whose Run-Shed returned Done.
// Each step is idempotent, so a resume re-runs the row from the top.
// It first hands the run's friction notes on, before the land lock, whether or not the child landed code.
// The hand-off runs only when the pair's loom.friction.model is set.
// It copies each live note of the task worktree into the run's subdirectory of the hub friction directory.
// That directory is a machine-local cache that a reflection outside the run reads.
// It copies and never moves, so the run's records archive keeps every note.
// A per-row mark lists the notes handed on, so a resume, or a goto back to Run-Shed, hands each note on once.
// It waits for the hub friction lock as for the land lock, for at most ten minutes.
// A wait given up or a failed copy only warns, since the reflection never changes a run's outcome.
// It takes the hub-level land lock for its whole body and pulls the prime.
// It runs the hub-wide `landing.deploy` command for a parent branch in `landing.deploy_branches`.
// It then prunes the board.
// Batten never pushes the prime itself.
// Before a deploy it asks the prime's landing pusher to push at once.
// It then waits for a fixed bound until origin's parent branch holds the landed tip.
// A deploy refuses unpushed work.
// A deploy that fails while origin still lacks the tip runs once more after the push.
// A stop on the pull's records side posts a notice too; any other clean landing posts none.
// A failed step is Stuck naming it.
// A pause seen during the land-lock, dirty-prime or push wait halts the row blocked, with no notice;
// the way back is `lym batten goto <slug> --to Land`, which clears the pause flag, then `lym batten run <slug>`.
//
// A Land or Worktree-Teardown stop the driver gave back sends one notice per stop (rownotice.go),
// so the orch is told only what the rule table, the tackler and the arbiter did not settle.
// Every marker that must last one batten run is named in runMarkerSuffixes.
// ClearRunMarkers clears them where batten seeds a fresh status.
//
// The package declares its own unexported entryErr and cancelErr helpers (ctx.go).
// It declares its own reportStuck carrier too (stuck.go).
// Each producer-owning package carries its own copy of them,
// so that no package depends on another only to share them.
package battenshed
