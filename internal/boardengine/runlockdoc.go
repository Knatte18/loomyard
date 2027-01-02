// runlockdoc.go holds the package documentation's sections on what a run's hold on its entry refuses:
// the run lock and the landing hold.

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
package boardengine
