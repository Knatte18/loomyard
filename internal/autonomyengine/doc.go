// Package autonomyengine is the autonomy module: the plain Go module that does full autonomy's board work.
// Every dobby builds one, and runs it only while its worktree's autonomy reading runs the module, read each tick,
// so a level change takes effect at the next tick with no restart.
// A Module is built with New over its Deps and driven by its dobby through Tick.
//
// The module acts only by running `lym` verbs as child processes, each under the module's unscoped program name.
// The board reads that name as no run agent, no orch and not the operator.
// It mails the orch through a creel client scoped to its program.
// That client signs `<shortname>:AUTONOMY`, or `<shortname>:<slug>:AUTONOMY` for a beam's dobby.
// Each mail is one `[autonomy]` line naming a forward file, whose instruction carries the item and its verdict.
// A mail asks for no reply: its instruction has the orch act through verbs, and the module reads no mail.
// Every action is recorded as a hub event whose actor is the module.
//
// The module carries one step: the offer of releasable draft tasks to the orch.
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
// Paths holds the module's directory, a never-tracked cache a fresh machine starts without:
// the offers' cache and the forwards directory, whose files go a week after their last write.
//
// The package imports no board, dobby, shuttle, creel-engine or tender package, which a test pins.
package autonomyengine
