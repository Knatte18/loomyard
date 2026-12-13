// Package autonomyengine is the autonomy module that every dobby runs once a tick.
// The module takes the posts a run sends to its orch parent and the lines the dobby hands on.
// It settles each by the autonomy level of its run, so an item reaches the orch only as that level allows.
// A Module is built with New over its Deps and driven by its dobby through Hand and Tick.
//
// Hand takes one line the dobby would mail the orch.
// The route row's verdict at the item's level decides whether the module takes it.
// Where it does not, the item's own post sends the line as before.
// Where it does, the module mails the orch one line naming a forward file, tagged with the item's run and topic.
// A chase line naming a question the module already forwards adds no item.
// A question goes out as a question, and the module keeps it in the relay record.
// The module's every action is recorded as a hub event.
//
// Tick runs once a dobby tick and takes four steps in order.
// It reads the module's creel mailbox.
// It forwards each post and question to the orch the post names, or to the dobby's orch.
// It settles the forwards creel gave up on and drops the entries whose original needs no answer.
// It marks every original it holds as tended, so creel's fallback sweep leaves them with the module.
// It writes the tick record once the mailbox read succeeded.
//
// A mailbox message whose handling fails holds back the messages behind it, since the read stays unread.
// So a failure ends the read, and the relay record counts the consecutive failed reads.
// On the last read the bound allows, every message whose handling fails is dropped and the read goes on,
// so the read is acknowledged within the bound however many messages fail.
// The count is shared, so a message first read on that last read is dropped on its first failure.
// The bound keeps the module fresh only while that many of the dobby's ticks pass within StaleAfter.
// The relay record lists each dropped message until its read is acknowledged, so a later read skips it.
// A dropped orch reply settles its forward's held original unanswered, so its asker waits no more.
// It drops the forward's entry even when creel refuses the settle.
// A dropped question with a fallback stays open for creel's fallback sweep.
// Each drop is recorded as a hub event, worded as sent where the message went out but recording that it did failed.
//
// The relay record maps each forwarded question's id to its original.
// It also lists the mailbox messages sent on whose read is not yet acknowledged, so a message is never forwarded twice.
// It survives a restart, so the orch's answer is relayed whenever it arrives.
// The module relays the answer to the original's asker as a reply signed as the module.
// The reply holds an instruction naming the orch as the answer's author, and under it the answer quoted as data.
// An original that is settled, moved to the orch or gone takes no reply, and the answer is dropped.
// Only the instruction is the module's text: a quoted message and a relayed answer are data under it.
//
// A question goes to an answerer instead where the answerer-start row gives lym the start at its run's level.
// The answerer is a cold agent started through shuttle in a pane.
// It runs on the model beam.answerer names, for beam.answerer_timeout_min.
// Both are read from the dobby's own beam.yaml at each start.
// It reads the run's board entry, decision record and plan and the repository, and writes only its verdict file.
// Its launch is read-only, so its shell guard and edit denies refuse every write but the verdict.
// The relay record keeps each answerer in flight, so a restarted module settles it.
// Tick reads each verdict.
// An answer goes to the asker as a reply signed as the module.
// The reply's instruction names the answer as the answerer's reading of the run's records.
// The answer is quoted under it.
// It goes only while the answerer-start row still gives lym at the level read when the verdict settles.
// Other ends send the question to the orch as the module forwards any question.
// The answerer's reason is quoted under it.
// The ends are these: an escalate; a level changed meanwhile; a reply creel refuses;
// a verdict that does not read past the deadline; and a deadline past.
// The deadline moves out by the answerer's waits at a usage limit.
// A question settled, moved to the orch or gone, or whose run left the dobby, ends its answerer with no hand-on.
// The module reads the level and its cell overrides per item.
// So a level dropped to off sends each item still in the mailbox to the orch under its off instruction.
// An answerer in flight then finishes.
//
// Tick also offers the orch the releasable draft tasks under the module's worktree.
// It does so where the release-draft row gives the orch the release.
// A draft task labelled `feature` also needs the feature-note row to give the orch that release.
// The module writes no release itself: the orch judges each offer and releases the draft or leaves it.
// It skips a parked draft, and a draft the raddle store lists as filed.
// A project offered through its members is thus held back while such a draft is one of them.
// Releasing the project would release that draft.
// A task of a done project or a beam is offered on its own, as is one of the project board.bundled_fixes_project names.
// A task of any other project is offered only through its project.
// That takes every draft member qualifying, and the row giving the orch the release at the project's own level too.
// Each offer's line names what each task depends on.
// The line also names the tasks sharing one of its module labels that run or stand released, bar one that waits on it.
// The relay record keeps a fingerprint of each offer's entries, so an offer goes out once until one of them changes.
// The waiting offers go out together once no waiting offer's entries have changed for a quiet window, read at each tick.
// A write within the window starts it again, so a draft the orch edits or releases at once gets no offer.
// Once one offer has waited three windows, every offer whose own entries have stood a window goes out,
// so a draft edited without end holds back no other.
// Every offer due at one tick goes out as one draft-offer item, its line holding one line per offer.
// The board is read again as the item is mailed.
// An offer naming a task no longer in draft is left out, and the next tick plans what is left of it.
//
// An answer the module relays to a run agent starts the agent's wait, which the relay record keeps.
// While it lasts, a held-turn notice of that agent, a run post a program signed, is batched in place of mailing it.
// The batch is a hub event for the batched report.
// It batches only where the autonomy-route row gives lym the notice at the run's level.
// A held-turn notice mailed instead, at another level or past the hour, ends the wait and drops the notice batched.
// A post or question of the agent's own ends the wait and drops every notice of the agent batched.
// A wait that lasts an hour after the answer ends on the next tick, and its newest batched notice goes to the orch.
// The module does not read the answer's words.
// An answer followed by silence counts as a wait, and the bound catches a stall.
//
// While an answerer works on a run agent's question, a held-turn notice of that agent is batched the same way.
// The answerer's entry in the relay record keeps the newest one.
// It goes to the orch, ahead of the question, only when the answerer hands the question on.
// An answer relayed to the agent drops it, as does an answerer ended with no hand-on.
//
// A run post, question or run notice that carries a halt stamp may hold its run.
// It does so only where the held-round-hold row gives lym the hold at the run's level.
// A halt stamped `settle: operator` holds the run with nothing more posted.
// A review or budget escalation whose round Deps.HeldRound reads as held holds the run.
// One `[operator] held <slug>:` line then goes to Slack.
// The relay record keeps each held halt, so one halt is taken up once.
// A hold or held line that fails stays owed, and Tick retries it.
// A hold refused because another machine owns the run is not retried.
// Once the hold succeeded the orch gets a post or notice of the halt for information.
//
// Before the module forwards a review escalation or a run-watch halt line, it reads the run's state again.
// A post or notice stamped as a review or budget escalation is dropped once its run has left the stop the stamp names:
// the run no longer awaits, or its status records a halt key other than the stamp's.
// A halt line is dropped once its run is no longer halted.
// The orch then gets nothing, so it is never asked to settle a round something else settled first.
// A drop is recorded as a hub event, and a state that does not read lets the item go out.
//
// The package declares the module's sender, its directory, its tick record and its relay record.
//
// Sender names the module's program.
// That is `<shortname>:AUTONOMY` for the prime's dobby and `<shortname>:<slug>:AUTONOMY` for a beam's.
// Paths holds the files under the module's directory, a never-tracked cache that a fresh machine starts without:
// the tick record, the relay record, the forwards directory and the answerers' directory.
// Tick prunes the last two, so neither grows without bound.
// A question's forward file goes once its relay entry does, and any other forward file a week after its last write.
// An answerer's directory goes once its relay entry is gone.
// The tick record holds the time of the module's last tick whose mailbox read succeeded.
// It is fresh while younger than StaleAfter.
// A reader that routes to the module, or that holds off a fallback, reads it so.
// A dead or stuck module leaves its record stale, and what would have gone to it goes to the orch.
//
// An Item is one thing the module takes, of one Kind, and a kind's settlement row gives its verdict.
// The module mails the orch a line that names a forward file under Paths' forwards directory.
// The file opens with one line naming the item's kind and verdict, which a test reads.
// Under it comes the instruction, built from a verdict stencil and a kind stencil read at call time.
// A chase or question may end with one more rule, from a stencil the level picks.
// Under that comes the original message, quoted as data in a fence the message cannot close.
// A notice's trailing autonomy stamp, which begins at StampSeparator, is left out of the quote.
// The instruction already applies the level.
//
// The package imports neither internal/creelcli, internal/orchroute nor internal/orchcli,
// so the routing rule and the creel wiring can import it.
package autonomyengine
