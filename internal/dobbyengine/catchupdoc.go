// catchupdoc.go holds the package documentation's section on the catch-up from origin:
// what it does with each run, when the dobby owes it and what waits for it.

// The catch-up:
//
//   - CatchUp brings this machine's view of its runs up to origin's after an absence, before any act rule answer.
//     It acts through the seams of CatchUpDeps, so the package imports no fabric or teardown package.
//   - A run owned here that is Ahead of origin gets PushOwed.
//     A run owned elsewhere gets HandOver, naming its owner.
//     A run whose code worktree has a detached HEAD lym did not make gets neither:
//     owned here and Ahead, or owned elsewhere, it is listed as Detached, so it fails nothing,
//     and its push or hand-over waits for a later push or catch-up once its branch is checked out again.
//     Outside a beam's own hand-over, the checkout owes no catch-up by itself;
//     a `lym batten run` pass of the run hands it over through its own catch-up.
//   - CatchUpReport lists the runs pushed, handed over, detached and owned here.
//     Every listed run counts as touched.
//   - The dobby posts one notice for each run a successful catch-up lists as Detached.
//     It posts again for that run only after a catch-up stops listing it.
//   - A detach is also told to the run's parent by a `lym batten run` pass whose catch-up lists its run.
//     So do a pass the dobby schedules without a catch-up, which reads the code worktree itself, and `lym adopt`'s.
//     Through CatchUpDeps.NoticeDetachOnce they and the dobby post one notice per detach between them.
//     A pass that finds the run no longer detached, or a dobby catch-up that stops listing it, forgets the notice.
//   - An unreachable origin returns an error wrapping ErrOriginUnreachable before any run is acted on.
//     A failed push or hand-over is joined into the returned error and the other runs go on.
//     A nil seam is a wiring error returned at once.
//   - The dobby owes the catch-up at a fresh start, after a sleep, at a re-exec only while State.CatchUp records a wait,
//     when a run's pass exits PassExitOwnedElsewhere,
//     when it exits PassExitOriginWait, PassExitCatchUpRefused or PassExitBoardPushDeferred,
//     and when a first pass exits PassExitOriginWait that the catch-up can still answer.
//     Deps.CatchUp with no PullBolt means no catch-up.
//   - While the catch-up is owed the tick spawns no pass, starts no task, takes no landing step and runs no tidy step.
//     A failure retries with a doubling delay and records State.CatchUp as a CatchUpWait,
//     which keeps when failures of its reason began and whether its notice went out.
//     A refused registration is noticed at once, and any other failure once, after 15 awake minutes, fresh starts included.
//     A wait on origin posts no notice of its own, since the push summary reports it.
package dobbyengine
