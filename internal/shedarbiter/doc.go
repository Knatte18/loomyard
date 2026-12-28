// Package shedarbiter is the arbiter call of a shed-driven recipe.
// It handles a stop the driver's rule table and tackler could not settle.
// It has a cold, stronger-model agent judge the stop and returns the agent's validated verdict.
//
// It is a told-geometry package: every path, clock, shuttle and reader reaches it through Deps,
// and it imports no cwd resolver and no CLI package.
// The records an attempt leaves are the ones every judge of a stop leaves;
// only the verdict, the envelope and the overridden mark are the arbiter's own.
//
// # The call
//
// A call spawns at most Settings.MaxSpawns agents per run, and no restart resets the count.
// A call moves no run itself.
// The in-flight marker stands from before the agent starts until the call settles the stop,
// so the settling verbs see the hold from the agent's first command.
// It tells the arbiter's own call from the parent's override.
// Every write of the marker is logged with its attempt, strand and deadline.
// Every write and removal is logged with why it was made.
// A call for a stop an earlier attempt already arbitrated spawns nothing:
// it returns that attempt's verdict, or waits on the attempt's live arbiter.
// An attempt already handed to the run's parent settles no later stop, not even one at the same stop key:
// the call then spawns a fresh arbiter within the budget, so a hand-on's question always belongs to the stop at hand.
// A call ends as a hand-on naming a cause when:
// a verdict file does not read; a run times out or dies;
// a resume's precondition fails; the run's parent overrode the attempt.
// A run that ends on an API error ends as a hand-on with cause `api-error`,
// and the hand-on's question names the error, so the stop reaches the run's parent at once rather than at the deadline.
// The attempt's deadline counts neither the time a pause covered the run nor the time the run waited at usage limits.
// A run that timed out before that deadline is attached again.
// Once the call reads a verdict file, it ends the arbiter's strand;
// a strand that fails to end is logged and the verdict stands.
// When no arbiter is live for an attempt, the call also stops the attempt's recorded strand;
// with no verdict to conclude, a stop that fails is an error and nothing is handed on.
//
// # An overridden attempt
//
// The run's parent may settle the stop itself while the arbiter judges it.
// It then marks the attempt overridden and stops the arbiter's strand.
// An overridden attempt ends as a hand-on with cause `overridden`, whatever verdict its arbiter left.
// Its question tells the parent to resume the run on its recorded decision, and it withdraws no decision.
// An overridden attempt's strand is stopped even when the mark lands before the start records it,
// and a later call for the stop does not wait on it.
//
// # The fix
//
// A driver that sets Deps.Worktree lets its arbiter make one fix of its own:
// it edits the task's code worktree and commits the edit on the task branch before it writes its verdict.
// The plan, the decision record and PATTERN entries still change only through the recipe's repair verbs.
// The arbiter must leave every change committed, on the branch and on top of the HEAD it found;
// otherwise a resume is handed on with cause `precondition`.
// In a worktree whose HEAD it found detached it must make no commit, since no branch would hold it.
// A resume after commits needs a goto target.
// The run's own rows, and their gates, then check the fix before the run goes on.
// A hand-on's question names the commits for the run's parent to keep or revert.
// A driver that leaves Deps.Worktree nil keeps its arbiter to a verdict, and its prompt says so.
//
// # The prompt
//
// Prompt returns the arbiter's prompt for one stop's paths and the description of the recipe whose run it judges,
// so the arbiter stencil itself names no recipe.
// The arbiter's rules are the same at every autonomy level, so the prompt names none.
// At a review escalation of cause `budget` it names the round's facts too.
// With them it names which of accept and continue the budget rules leave open.
//
// # A budget escalation
//
// The budget rules may close the decision the arbiter recorded at a `budget` escalation.
// A resume over such a decision is handed on with cause `precondition`.
// Every hand-on withdraws such a decision, so no later resume applies it and the run's parent records its own.
// A decision the parent recorded is never withdrawn, also when it was recorded while a timed-out arbiter is wound up.
// An accepted `budget` round may leave BLOCKING findings open at a row where the task's scope is closed.
// A resume over that round carries a board note listing them, which the driver files before the run goes on.
//
// # Rulings and the extra round
//
// Once the task's scope is closed, the arbiter's resume may list the decision findings it ruled on its own.
// A resume carrying rulings at an open scope, or at a stop with no decision finding to rule, is handed on.
// Each ruling is recorded in the `## Rulings` section of the run's decision record.
// A ruling's follow-up is work the run does not do.
// It leaves a board note in the task's project, titled by the work and carrying the module labels the arbiter names;
// the driver files it before the run goes on.
// The prompt also names whether the segment's one extra round past the hard cap is open, which the arbiter grants itself.
//
// # A tackler's hand-back
//
// A driver may hand the arbiter a tackler's hand-back before the run's parent.
// Input then names the tackler's verdict file, and so does the prompt.
// The arbiter takes the tackler's recommended option, or its own, where the call stays within the task's goal and record:
// it records the call through the recipe's repair verbs and resumes the run, and hands the stop on otherwise.
//
// # The resume
//
// ConsumeAttempt applies a resume verdict on a re-launch of the loop that names its attempt:
// it marks the attempt applied and performs the goto.
// When the status write fails, the attempt is left unapplied and the re-launch can be made again.
package shedarbiter
