// Package autonomyengine is the autonomy module: the plain Go module that does full autonomy's board work.
// Every dobby builds one, and runs it only while its worktree's autonomy reading runs the module, read at each call,
// so a level change takes effect at the next call with no restart.
// A Module is built with New over its Deps and driven by its dobby through Hand and Tick.
//
// The module acts only by running `lym` verbs as child processes, each under the module's unscoped program name.
// The board reads that name as no run agent, no orch and not the operator, and admits from it only a note's removal.
// It mails the orch through a creel client scoped to its program.
// Triage, sweep and triage-conclusion lines go only to the orch of the dobby's own worktree, while that orch is live.
// Every other mail goes to the orch Deps.Orch resolves.
// That client signs `<shortname>:AUTONOMY`, or `<shortname>:<slug>:AUTONOMY` for a beam's dobby.
// Each mail is one `[autonomy]` line naming a forward file, whose instruction carries the item and its verdict.
// A mail asks for no reply: its instruction has the orch act through verbs, and the module reads no mail.
// An instruction that puts an item to the operator names the channel stopclass.OperatorReach answers for its level.
// Every action is recorded as a hub event whose actor is the module.
//
// # The lines the dobby hands
//
// Hand takes one line the dobby would post the orch for a step a module row covers, and returns its outcome.
// The dobby sets its triage memory by that outcome.
// It decides each item by stopclass.Decide at the item's own reading.
//
//   - A triage or sweep line asks the note-to-task row at its notes' reading.
//     On module the module runs `lym board triage start` over the line's notes, and the outcome names the notes it left out.
//     A start refused over a live agent, or one that left out every note, drops the line and mails no one.
//     Any other refusal mails the orch the line with the refusal quoted.
//     Where the worktree's own level refused, that mail puts the line to the operator.
//     On operator the module mails the orch the line with the instruction to put it to the operator.
//   - A triage agent's conclusion, its settle line or its hand-on, is mailed to the orch.
//   - An intake conclusion is mailed to the orch, and the module remembers the issues it reports failed and waiting.
//   - A board-tidy report has its removal list read from the report's `## Removals` section.
//     Each listed note the tidy-remove-note row gives the module at its own reading is read again with `lym board get`.
//     It goes with `lym board remove`, its why naming the commit, only while it is an unparked note and no Sketch,
//     with no outsider text and no recurrence, and with the revised time the agent read.
//     The orch is then mailed the report with each note removed and each note skipped with why.
//     The cache keeps each removal and skip as it is made, so a line handed again is mailed from it.
//     It drops them once the line is mailed.
//     A tidy that gave no report, and a removal list that does not read, are mailed with no removal.
//
// A line that reaches no one, as when its mail fails, a verb gives no output or the module does not run, is due again.
//
// # The timers
//
// Tick runs on each probe tick of the dobby.
// It offers the orch the releasable draft tasks.
// It reads the plan from `lym board release-offers` at most once a minute, which prints the plan and writes nothing.
// The plan offers a draft where the release-draft row gives the orch the release at the draft's own level.
// The module writes no release itself: the orch judges each offer and releases the draft or leaves it.
// The cache under the module's directory keeps the revised time of each offer's entries.
// An offer goes out once until one of them is revised.
// An older build or the relay's takeover may store a key before the module read the entries.
// Such a key is converted to the revised times of the first read, so no standing draft is offered again.
// The waiting offers go out together once no waiting offer's entries have changed for a quiet window, read at each tick.
// A write within the window starts it again, so a draft the orch edits or releases at once gets no offer.
// Once one offer has waited three windows, every offer whose own entries have stood a window goes out,
// so a draft edited without end holds back no other.
// Every offer due at one tick goes out as one draft-offer item, its line holding one line per offer.
// Just before the mail, the module reads each task of each offer with `lym board get`.
// An offer naming a task no longer in draft is left out, and the next tick plans what is left of it.
//
// Tick also runs the intake timer, where the dobby gives it an interval and the intake row gives the module the step.
// Once an interval it runs `lym board intake start`, leaving out each issue an agent reported failed,
// and each issue already named as waiting for vetting while it reads untrusted.
// The cache drops a failed issue once the verb's left-out list lacks it, and a named one once that list shows it trusted.
// A listing that started no agent owes triage its line, and the orch is mailed the waiting issues it printed, once.
// A listing that printed a flood of waiting issues started no agent.
// It mails the orch one line naming their count and first numbers.
// No later listing mails another until one finds no flood.
//
// Paths holds the module's directory, a never-tracked cache a fresh machine starts without.
// It holds the cache of offers, intake memory and tidy removals, and the forwards directory.
// A forward file goes a week after its last write.
//
// The package imports no board, dobby, shuttle, creel-engine or tender package, which a test pins.
package autonomyengine
