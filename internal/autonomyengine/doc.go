// Package autonomyengine is the autonomy module: the plain Go module that does the board work with auto on.
// A Module runs only while its worktree's autonomy reading runs the module, read at each call,
// so a level change takes effect at the next call with no restart.
// A Module is built with New over its Deps and driven through Hand and Tick.
//
// The module acts only by running `lym` verbs, each under the module's unscoped program name.
// Under that name, the only board write open to it is a note's removal.
// Triage, sweep and triage-conclusion lines go only to the orch of the dobby's own worktree, while that orch is live.
// Every other mail goes to the orch Deps.Orch resolves.
// Its mail is signed `<shortname>:AUTONOMY`, or `<shortname>:<slug>:AUTONOMY` for a beam's dobby.
// Each mail is one `[autonomy]` line naming a forward file, whose instruction carries the item and its verdict.
// A mail asks for no reply: its instruction has the orch act through verbs, and the module reads no mail.
// An instruction that puts an item to the operator names the operator's channel at the item's level.
// Every action is recorded as a hub event whose actor is the module.
//
// # The lines the dobby hands
//
// Hand takes one line the dobby would post the orch for a step a module row covers,
// and returns its outcome, which the triage memory is set by.
// Each item is decided at its own reading.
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
//     A listed note is removed with `lym board remove`, its why naming the commit,
//     only where the tidy-remove-note row gives the module the step at the note's own reading,
//     and only while it is an unparked note, no Sketch and no dossier,
//     with no outsider text and no recurrence, and with the revised time the agent read.
//     The orch is then mailed the report with each note removed and each note skipped with why.
//     It is mailed to no one when no note was skipped, its `## Left to decide` section holds the one item `- none`
//     and its `## Removals` section holds no line but the removals read.
//     A line handed again before its mail went out is mailed with the removals and skips already made.
//     A tidy that gave no report, and a removal list that does not read, are mailed with no removal.
//
// A line that reaches no one is due again.
//
// # The timers
//
// Call Tick on each probe tick of the dobby.
// It offers the orch the releasable draft tasks.
// It reads the release plan from `lym board release-offers` at most once a minute.
// A draft is offered where the release-draft row gives the orch the release at the draft's own level.
// The module writes no release itself: the orch judges each offer and releases the draft or leaves it.
// An offer goes out once until one of its entries is revised.
// A draft a triage agent made is offered at the first plan read after TriageSettled names it.
// It waits like any other when it, or another entry of its project's offer, was revised lately by someone else.
// The other waiting offers go out together once none of their entries have changed for a quiet window, read at each tick.
// A write within the window starts it again, so a draft the orch edits or releases at once gets no offer.
// Once one offer has waited three windows, every offer whose own entries have stood a window goes out,
// so a draft edited without end holds back no other.
// Every offer due at one tick goes out as one draft-offer item, its line holding one line per offer.
// It names the waits between its own drafts, and marks each wait that rests on a directory alone.
// An offer naming a task no longer in draft when it is due to be mailed is left out,
// and the next tick plans what is left of it.
//
// Tick also runs the intake timer, where TickInput gives it an interval and the intake row gives the module the step.
// Once an interval it runs `lym board intake start`, leaving out each issue an agent reported failed,
// and each issue already named as waiting for vetting while it reads untrusted.
// A failed issue is forgotten once the verb's left-out list lacks it, and a named one once that list shows it trusted.
// A listing that started no agent owes triage its line, and the orch is mailed the waiting issues it printed, once.
// A listing that printed a flood of waiting issues started no agent.
// It mails the orch one line naming their count and first numbers.
// No later listing mails another until one finds no flood.
//
// Paths holds the module's directory, a never-tracked cache a fresh machine starts without.
// It holds the cache of offers, settled drafts, intake memory and tidy removals, and the forwards directory.
// A forward file goes a week after its last write.
//
// The package imports no board, dobby, shuttle, creel-engine or tender package, which a test pins.
package autonomyengine
