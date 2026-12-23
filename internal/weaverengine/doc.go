// Package weaverengine is Weaver, the `weaver` implementer of tapestry's implementer row.
// Weaver builds a plan's batches as cold strands and climbs a model ladder when an attempt fails.
//
// Its `weaver.yaml` keys follow.
// `weaver.ladder` holds the model-specs a batch attempt climbs in order.
// `weaver.attempt_timeout_min` is the minutes one batch attempt's strand may run, its gate waits and fixers included.
// A strand that a crashed call left gets those minutes again from the attach.
// `weaver.fixer_timeout_min` is the minutes a plan-level verify fixer may run.
// `weaver.verify_gate` is the gate key of the plan-level verify its Done rests on.
// The local override layer cannot change `weaver.verify_gate`, since a narrower key would hollow that guard.
// `weaver.batch_profile` names the batcher.yaml profile that groups the cards into batches;
// the template names dag, which groups cards that touch the same code within a context budget per batch,
// and its ladder climbs from Sonnet to Opus.
// A batch may hold cards that are not adjacent in the plan;
// batch numbers, each its first card's, still ascend, but they skip the cards an earlier batch holds.
// A begun batch keeps the cards it was begun over until it is recorded, and only the cards outside it are grouped again.
// A plan edit that makes one of its cards depend on an unbuilt card outside it is refused.
//
// Weaver's durable run directory is `_lym/weaver/`.
// It holds the state file, the per-attempt reports, `journal.md`, `summary.md` and `outcome.yaml`.
// Its prompts and locks sit under `.lym/weaver/`.
//
// An attempt's report path is fixed before its strand spawns, so a crash leaves the strand's identity on disk.
// Every attempt and every verify fixer has its own output file, so a probe finds a strand's run by that file alone.
// The journal appends one entry per attempt, and a heading already in it makes a second append a no-op.
// An entry carries the report's journal and the files and spans the report lists under reads,
// so a later batch reads those spans directly.
//
// An attempt's prompt carries the slice of the plan and the run's records its cards need, rendered by Go.
// For each card it holds the card's text and Card Index entry.
// It holds the run journal and the plan's Shared Decisions and Rename mechanic.
// It holds the Card Index entries of the cards whose targets its cards use.
// It also holds the decisions its cards cite by id, and every added-after-Discussion entry.
// It names the whole decision record only for a conflict, so the strand reads no whole plan or record file.
//
// One batch attempt is one cold strand started through StrandRunner, with one gate entry of its own:
// a `card` gate call over every card of the batch, which runs the cards' own packages alone.
// The packages that depend on them, the guard tests and the main packages run once, in the plan-level verify.
// The entry runs its `lym gate test` call through `verifytree.Verify`, so the agent fixes its own gate failures.
// A waited attempt is judged into one verdict.
// An OK report with every gate passed is recordable.
// A FAILED report, a gate that still fails, a timeout and a missing or unparseable report are failures.
// A dead strand, a provider API error and a wait error from reed are machinery losses.
// A NEEDS_PARENT report stops the run for its need.
// A NEEDS_PARENT report may name `lym drift amend` in its need.
// The row's drift gate entry, failing under such a report, ends the attempt with no further re-prompt.
// A pass_on_cap drift entry never does.
// Only the parent's drift amendment accepts a drift the batch intends.
//
// Every attempt that ends, whatever its verdict, is recorded the same way:
// its outcome and cause, the batch's end commit and the report's journal entry are saved and committed.
// A recordable attempt first passes the secret file check, the clean-tree check and the head check.
// It then passes the shared post-batch checks of `runplan`.
// A pass takes the batch's record terminal done.
// A batch whose commits add a secret file is never recorded, also when a later commit deletes the file.
// The parent branch's commits that a merge brought in are not the batch's own.
// The shipped patterns and the hub's `fabric.secret_paths` name such a file.
// It stops the row for the run's parent, since a further attempt cannot take the file out of the history.
// A re-entry over a stopped batch makes the same check and starts nothing on a hit.
// Any other finding fails the attempt, and the next attempt is told it.
//
// After the last batch, the plan-level verify runs the hub's verify gate call through `verifytree.Verify`.
// A failure is rerun once, and a pass on the rerun is flaky.
// A pass that ran the call replaces the unrun-tests record when its log names unrun tests.
// Otherwise it only takes the tests it ran off the record.
// A run is never rerun when it judged no code or its only failures are test packages over time, cost or test count:
// it stops the row with no fixer, and so does the batch gate.
// A rerun that passes a failure beside budget findings stops the row on those findings alone.
// It first drops the call's verified-tree entry, so the verify runs again after the stop.
// A failure that survives goes to one cold verify fixer on the next ladder rung.
// Weaver runs the verify again after it.
// The fixer carries no gates, since the re-run of the verify judges it.
// A verify that still fails after the last fixer stops the row with a reason that says how many fixers ran.
// Run returns one gate span per run of the verify and one rework span per fixer, which the row records as gate spans.
//
// Run is the row's producer body, holding `run.lock` in the scratch directory for its whole call.
// A failed attempt climbs a rung, and a lost one is retried once on its rung first.
// A failure on the last rung, a needs-parent report and a verify that no fixer clears each stop the row.
// Every stop is returned as a stuck result, except one whose cause is a build skew:
// a board stencil or a hub config that a lym build newer than the running one wrote.
// Such a stop is returned as an error wrapping ErrBuildSkew.
// The row then halts failed with the skew's class and the skew's own way forward, a driver of the newer build.
// Only a Done return writes `outcome.yaml` and `summary.md`, and Run removes both on entry.
// The summary names each batch's files changed outside its targets and its `Pattern-Departure:` trailers.
//
// A call of Run settles what an earlier call left before it begins any batch.
// An attempt recorded in flight is probed by its report path, even when its strand's guid was never recorded.
// A run not found carries no gate verdict and counts as a machinery loss.
// The open batch then continues from its last attempt, which a crash never resets.
//
// A call that finds a stop record re-enters it.
// The begun batches stay as recorded, and the plan's other cards, those added since included, are batched after them.
// A plan that changes the card set of a begun batch, or the text of a done batch's card, is refused.
// So is one in which a card of a kept batch depends on a card outside the kept batches.
// The plan baseline is restamped, so an edit to a card not yet built carries into the next attempt.
// A needs-parent stop starts again on the rung that asked.
// A verify stop runs the verify again, after the batches of any card added since.
// An attempt may ask for a drift amendment over a failing drift gate.
// The needs-parent stop it leaves refuses until the parent records one.
// The refusal comes before the restamp and starts nothing.
// The attempt that re-enters a needs-parent stop is told the need, the drift amendments recorded since the stop,
// and that the gates judge the tree before it asks the parent again.
// A stopped batch whose checks and batch gates pass at HEAD is recorded done with no spawn.
// A row with gate entries of its own never takes that path.
// Any other stopped batch gets one attempt on the last rung.
// A verify re-entered with no card left to build that fails again gets one fixer on the last rung.
// The stop record is cleared the moment a batch is recorded done or the verify passes.
// A verify stop re-entered over a plan with cards still to build is cleared too.
// The fixers that ran before it still count toward the ladder,
// so a verify that fails after those cards stops the row when every rung is spent.
//
// Reset starts a run over for `lym weaver reset`.
// It refuses while the run lock is held, over a state with no begun batch, and during a merge.
// It also refuses over live strands of the run unless told to stop them, and over tracked paths the run did not leave.
// A reset-pending marker in the scratch directory stands from before the move until the commit lands,
// so a reset whose commit failed is finished by running it again.
//
// RunState is the one seam every loom reader of the run's state goes through.
// It refuses a state file that does not load, naming how to repair it.
package weaverengine
