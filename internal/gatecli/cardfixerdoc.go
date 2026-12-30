// cardfixerdoc.go holds the package documentation's section on the cold fixer a red card gate hands its failure to.

// # Card fixer
//
// A red `lym gate test --gate <key>` agent call hands its failure to a cold fixer when the key's `fixer` is set.
// The call answers with the re-run's result, unless the fixer's edits would get into the card's commit or undo its work.
// `fixer` is allowed on the `card` key alone, so only the card gate hands off;
// only a capped call reaches a runner;
// an operator's call, a `--wait` call and a call inside an enclosing slot never do.
// A call outside a hub, with no slug, or for a key or role that does not hand off ends as it does without a fixer.
// A fixer that cannot be set up ends the same way, after the runner logs why.
//
// Before the gate runs, a live fixer an earlier run left is waited on, and its files are formatted as described below.
// A fixer record that cannot be read ends the call with exit 1 and the way forward, and the gate does not run:
// the fixer it names may still be editing the tree.
// With the card fixer on, stderr names the files changed since that fixer started, also when a failed wait stopped it.
//
// On a red verdict, once the slots are released, the runner writes the phase `fixing`.
// It writes the stderr report to `fixer-report.md` and spawns one fixer with the shared cold frame and the card body.
// The body lists the commits the task branch holds beyond its parent branch, the plan's earlier cards among them,
// so a fixer sees a move that left a guard's allowlist entry stale.
// While `gate.format` is true it then formats the files the fixer's commits changed and those left uncommitted.
// The formatting of committed files gets a commit of its own, and that of uncommitted ones stays uncommitted.
// It then runs the gate again.
// It appends the fixer's reply or the dead note to the re-run's stderr under `## Cold fixer reply`.
// A line above the reply says it is older than the re-run and describes the earlier, failed run.
// A line below it names every file the fixer changed, committed or not, as the worktree shows them and not the reply.
// `fixer-start.json` holds the worktree's content from before the fixer, which that line compares with.
// The fixer commits its edits outside the caller's uncommitted card work, so the card's commit holds only the card.
// Such a commit's subject is `fix: <summary>`, which the verb's help states.
// An edit it left uncommitted there, a path dirty after it that the red run's tree had clean, ends the call:
// the gate does not run again, a line names the paths and the way forward, and the exit is the first run's.
// The fixer's reply then follows the first run's report, with no line calling it older.
// The same holds for a path of the card's uncommitted work that the fixer committed or reverted.
// A pass, an abandoned exit, a `card-verify` request and a refusal end with the first run's result.
// So does a failed spawn.
// So does a red verdict holding the line of a failure that judged no code, which `gateslot.FindUnjudged` finds.
// So does a red verdict whose budget line states no other failure, since cutting tests to a time is the writer's call;
// the report a fixer gets for other failures leaves the budget line out.
// A passed lease or a terminating signal during the phase stops the fixer and the run ends abandoned.
// A caller's repeated call joins a run in the phase `fixing` with no `tree_changed`, whatever the fixer changes.
// Bound: one fixer per red call, which Go bounds;
// the number of red calls per card is left to the implementer.
// Bound: a fixer's own gate call never hands off, and its strand name keys it apart from the call waiting on it.
package gatecli
