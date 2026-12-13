// Package shedarbiter is the arbiter call every shed-driven recipe's Go driver uses.
// It handles a stop the driver's rule table and tackler could not settle.
// It spawns a cold, stronger-model agent through shuttle.
// It waits for the agent's verdict file and returns the validated verdict.
//
// It is a told-geometry package: every path, clock, shuttle and reader reaches it through Deps,
// and it imports no cwd resolver and no CLI package.
// The records an attempt leaves (attempt, marker, verdict, envelope) stay in loomengine.
// The call writes and reads them there.
//
// # The call
//
// A call spawns at most Settings.MaxSpawns agents per run.
// The count comes from the attempt records on disk, so no restart resets it.
// A call renders the arbiter's prompt before it records the attempt,
// so a render failure records no attempt and spends no spawn.
// A call moves no run itself.
// The in-flight marker stands from before the agent starts until the call settles the stop,
// so the settling verbs see the hold from the agent's first command.
// They read it to tell the arbiter's own call from the parent's override.
// A start that fails removes it, as does a failed record of a strand the call stopped;
// a call that cannot stop its arbiter leaves it standing until its deadline.
// Every write of the marker is logged with its attempt, strand and deadline.
// Every write and removal is logged with why it was made.
// A call for a stop an earlier attempt already arbitrated spawns nothing:
// it returns that attempt's verdict, or waits on the attempt's live arbiter.
// A call ends as a hand-on naming a cause in four cases:
// a verdict file does not read; a run times out or dies;
// a resume's precondition fails; the run's parent overrode the attempt.
// A run that ends on an API error ends as a hand-on with cause `api-error`,
// and the hand-on's question names the error, so the stop reaches the run's parent at once rather than at the deadline.
// The attempt's deadline counts no time the arbiter's run waited at usage limits.
// Before every check against it, the deadline moves out by that wait.
// A run that timed out before it is attached again.
// Every refusal ends with Deps.HandBackWayForward, which names the verb that shows the stop.
//
// # An overridden attempt
//
// The run's parent may settle the stop itself while the arbiter judges it.
// It then marks the attempt overridden and stops the arbiter's strand.
// An overridden attempt ends as a hand-on with cause `overridden`, whatever verdict its arbiter left.
// Its question tells the parent to resume the run on its recorded decision, and it withdraws no decision.
// A mark that lands before the start records the arbiter's strand makes the call stop that strand once the start returns.
// A later call for the stop that finds the strand of an overridden attempt stops it instead of waiting on it.
//
// # The fix
//
// A driver that sets Deps.Worktree lets its arbiter make one fix of its own:
// it edits the task's code worktree and commits the edit on the task branch before it writes its verdict.
// The plan, the decision record and PATTERN entries still change only through the recipe's repair verbs.
// The arbiter must leave every change committed, on the branch and on top of the HEAD it found;
// otherwise a resume is handed on with cause `precondition`.
// A resume after commits needs a goto target.
// The run's own rows, and their gates, then check the fix before the run goes on.
// A hand-on's question names the commits for the run's parent to keep or revert.
// A driver that leaves Deps.Worktree nil keeps its arbiter to a verdict, and its prompt says so.
//
// # The prompt
//
// Prompt fills the arbiter stencil over one stop's paths and the description of the recipe whose run it judges,
// so the stencil itself names no recipe.
// It also names the run's autonomy level.
// At a review escalation of cause `budget` it names the round's facts too.
// With them it names which of accept and continue the budget rules leave open.
//
// # A budget escalation
//
// The budget rules may close the decision the arbiter recorded at a `budget` escalation.
// A resume over such a decision is handed on with cause `precondition`.
// Every hand-on withdraws such a decision, so no later resume applies it and the run's parent records its own.
// An accepted `budget` round may leave BLOCKING findings open at a row where the task's scope is closed.
// A resume over that round carries a board note listing them, which the driver files before the run goes on.
//
// # Rulings and the extra round
//
// Where the settlement table gives the arbiter its rulings, its resume may list the findings it ruled on its own.
// The prompt names whether the rulings are open, and a resume carrying rulings the table does not give it is handed on.
// Each ruling is recorded in the `## Rulings` section of the run's decision record.
// The run's agents and reviewers read it there.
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
// The stop is eligible only where the settlement table gives lym that call at the run's level.
//
// # A brokered call
//
// A tented caller reaches no attempt record, so it sets Deps.Brokered to a closure that settles the stop on the host.
// Settle then answers that closure's envelope and spawns nothing.
// DeferredNote and SettleRulings answer no note and no error.
// The host's own call already filed the deferred-findings and ruling notes before it recorded the envelope.
//
// # The resume
//
// ConsumeAttempt applies a resume verdict when the driver re-launches the loop naming its attempt:
// it checks the run against the attempt under the status lock, marks the attempt applied and performs the goto.
package shedarbiter
