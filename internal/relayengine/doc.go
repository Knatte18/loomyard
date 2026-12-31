// Package relayengine is the run relay that every dobby runs once a tick, at every autonomy level.
// The relay takes the posts a run sends to its orch parent and the lines the dobby hands on, and relays them to the orch.
// A Relay is built with New over its Deps and driven through Hand and Tick.
//
// Hand takes one line the dobby would mail the orch.
// A line handed with no sender is signed in its forward file by the relay's own program.
// The relay mails the orch one `[relay]` line naming a forward file, tagged with the item's run and topic.
// A chase line naming a question the relay already forwards adds no item.
// A question goes out as a question, and the relay keeps it in the relay record.
// The relay's every action is recorded as a hub event.
//
// Tick runs once a dobby tick.
// It reads the relay's creel mailbox.
// It forwards each post and question to the orch the post names, or to the dobby's orch.
// It settles the forwards creel gave up on and drops the entries whose original needs no answer.
// The entry of a question creel moved to the orch stays while its run does,
// so a late reply to its forward is answered with the step that answers the question.
// It marks every original it holds as tended, which keeps them with the relay through creel's fallback sweep.
//
// A mailbox message whose handling fails holds back the messages behind it.
// So a failure ends the read, and the relay record counts the consecutive failed reads.
// On the last read the bound allows, every message whose handling fails is dropped and the read goes on,
// so the read is acknowledged within the bound however many messages fail.
// A message first read on that last read is dropped on its first failure.
// The bound keeps the relay fresh only while that many of the dobby's ticks pass within StaleAfter.
// The relay record lists each dropped message until its read is acknowledged, so a later read skips it.
// A dropped orch reply settles its forward's held original unanswered, so its asker waits no more.
// It drops the forward's entry even when creel refuses the settle.
// A dropped question with a fallback stays open for creel's fallback sweep.
// The orch is told of a dropped reply of its.
// A notice that does not reach it stays in the relay record, and Tick retries it until the notice's run leaves the dobby.
// Each drop is recorded as a hub event, worded as sent where the message went out but recording that it did failed.
//
// The relay record maps each forwarded question's id to its original.
// It also lists the mailbox messages sent on or settled whose read is not yet acknowledged, so a later read skips them.
// A message whose listing failed to be written after it went out is handled again.
// After a read that succeeds, both that list and the list of dropped messages lose some ids:
// those of messages no longer unread in the mailbox, also of those that left it some other way.
// A message creel keeps unread but leaves out of a read stays listed.
// So does a read question whose log retention cut back to a snapshot, until that log is gone.
// It survives a restart, so the orch's answer is relayed whenever it arrives.
// The relay relays the answer to the original's asker as a reply.
// The reply holds an instruction naming the orch as the answer's author, and under it the answer quoted as data.
// An original that is settled, moved to the orch or gone takes no reply, and the answer is dropped.
// Only the instruction is the relay's text: a quoted message and a relayed answer are data under it.
//
// The relay record also maps each forwarded post of a strand to that strand, until the post's run leaves the dobby.
// A post about no run stays until creel's log of it is gone.
// Every reply of the orch to such a forward goes to the strand, as an answer to a question does.
// A sender that had already ended at the forward takes none, and neither does a later strand of its name.
// It starts no wait, since the sender of a post may not be waiting.
// An agent's reply to mail the relay sent it goes to the orch as a post of the agent, which the orch can answer in turn.
// A reply of the orch that reaches nobody is told to the orch in a notice, whatever it answers.
// The notice gives the reason, the reply's text and the step to take.
// Where creel moved the question to the orch, the step is to answer it.
// Elsewhere it is to post to the sender while its strand stands, and else to the agents of the run that run now.
//
// A question goes to an answerer first; a question no answerer starts on goes to the orch.
// A raddle agent's question goes straight to the orch.
// Most of what it asks, the split's approval or a change to the Sketch's record, no answerer may settle.
// The answerer is a cold agent started in a pane.
// It runs on the model beam.answerer names, for beam.answerer_timeout_min.
// Both are read from the dobby's own beam.yaml at each start.
// It reads the run's board entry, decision record and plan and the repository, and writes only its verdict file.
// Its launch is read-only.
// The relay record keeps each answerer in flight, so a restarted relay settles it.
// Tick reads each verdict.
// A list the answerer gave where the verdict takes one string reads as that string, its items joined into one.
// An answer goes to the asker as a reply.
// The reply's instruction names the answer as the answerer's reading of the run's records.
// The answer is quoted under it.
// A decide verdict carries a decision the run's records settle, which the relay has lym record.
// The relay runs `lym loom decision add --by answerer` under its own name, so the answerer's launch stays read-only.
// It then answers the asker with the decision, as it relays an answer.
// It lists the decision for the orch in the batched report, which wakes no orch.
// An answer retried on a later tick records the decision once.
// Other ends send the question to the orch as the relay forwards any question.
// The answerer's reason is quoted under it.
// The answerer hands on every question that asks for a step only the operator can take, naming the step's command.
// The relay then files one user note naming that command, with `lym board upsert` under the relay's name.
// Its slug is built from the run's slug and the question's id, so it is filed once.
// The relay record keeps the step with the row and row exits the run's status stood at when the note was filed.
// A row exit is a history entry whose outcome ends a visit to a row, so a halt at the same row leaves the note open.
// Tick closes the note done once the status stands at another row or counts more row exits,
// or the run leaves the dobby.
// A note that fails to file or close stays owed, and Tick retries it.
// The ends are these: an escalate; a reply creel refuses; a decision lym does not record, sent with the cause;
// a verdict that does not read past the deadline; and a deadline past.
// The deadline moves out by the answerer's waits at a usage limit.
// A question settled, moved to the orch or gone, or whose run left the dobby, ends its answerer with no hand-on.
//
// An answer the relay relays to a run agent starts the agent's wait, which the relay record keeps.
// While it lasts, a held-turn notice of that agent, a run post a program signed, is batched in place of mailing it.
// The batch is a hub event for the batched report.
// A held-turn notice mailed instead, past the hour, ends the wait and drops the notice batched.
// A post, question or reply of the agent's own ends the wait and drops the notice batched.
// The end of the agent's strand ends the wait and drops the notice batched too.
// A strand missing from the listing counts as ended only on the second tick in a row.
// A new strand under its name ends the wait at once,
// and a notice batched while the listing was unknown is then mailed, since it may be the new strand's.
// A wait that lasts an hour after the answer ends on the next tick, and its newest batched notice goes to the orch.
// The relay does not read the answer's words.
// An answer followed by silence counts as a wait, and the bound catches a stall.
//
// While an answerer works on a run agent's question,
// or the question is still being handed on, a held-turn notice of that agent goes to the batched report too.
// It never goes to the orch, also when the question does: the question tells what the agent waits for.
//
// A run post, question or run notice of a halt stamped `settle: operator` holds its run for the operator.
// The relay posts nothing to Slack for it.
// The hold's note names the step of a halt of class operator-step, read from the run's status, and else the halt.
// Such a halt, and any such halt of a run under an approved goal, also gets one user note on the board.
// The relay files it with `lym board upsert` under its own name.
// The user note of a run under an approved goal goes into the goal's project, marked as a step the goal needs.
// The note names the run, the step and the commands that close the note, lift the hold and resume the run.
// A status that names no step gives the note the hand-back's own words instead.
// A halt taken up with no hand-back gives it the halt's error text.
// The note's slug is built from the run's slug and the halt's key, so it is filed once.
// One halt is taken up once.
// A halt may be found to be an operator's step only later, such as after its goal is approved, and it then gets its note.
// A hold or a note that fails stays owed, and Tick retries it.
// A hold refused because another machine owns the run is not retried.
// HoldOperatorStep takes up a halt of class operator-step the same way, from the halt's own error text,
// so a hand-back that never reached the relay still holds the run.
// Once the hold succeeded the orch gets a post or notice of the halt for information.
//
// Before the relay forwards a review escalation or a run-watch halt line, it reads the run's state again.
// A post or notice stamped as a review or budget escalation is dropped once its run has left the stop the stamp names:
// the run no longer awaits, or its status records a halt key other than the stamp's.
// A halt line is dropped once its run is no longer halted.
// It is dropped too while the run awaits at an escalated round that already holds a recorded circling decision.
// The run's status shows the resume only once the row runs again.
// A post or notice stamped as an escalation is not dropped for that decision.
// So the hand-back of an arbiter that handed on still reaches the orch.
// A drop is recorded as a hub event, and a state that does not read lets the item go out.
//
// # Files and freshness
//
// Sender names the relay's program.
// That is `<shortname>:RELAY` for the prime's dobby and `<shortname>:<slug>:RELAY` for a beam's.
// Paths holds the files under the relay's directory, a never-tracked cache that a fresh machine starts without:
// the tick record, the relay record, the forwards directory and the answerers' directory.
// Tick prunes the last two, so neither grows without bound.
// A question's forward file goes once its relay entry does, and any other forward file a week after its last write.
// An answerer's directory goes once its relay entry is gone.
// The tick record holds the time of the relay's last tick whose mailbox read succeeded.
// It is fresh while younger than StaleAfter.
// Routing to the relay, and holding off a fallback, go by that freshness.
// A dead or stuck relay leaves its record stale, and what would have gone to it goes to the orch.
//
// An Item is one thing the relay takes, of one Kind, and the kind gives its verdict.
// A question, post, notice, chase or gate hold of a run is the orch's to settle at every level.
// So is a failed action.
// The note-to-task row decides a triage line at the item's level.
// The relay mails the orch a line that names a forward file under Paths' forwards directory.
// The file opens with one line naming the item's kind and verdict.
// Under it comes the instruction, built from a verdict stencil and a kind stencil read at call time.
// A chase, a question and a failed action end with one more rule, from a stencil of their own.
// A failed action's rule says who releases it again: the orch, or the operator alone.
// An item that goes to the operator, or that the orch may put to them, names a channel for that.
// The item's level decides which one.
// That channel's words come from a stencil of their own.
// Under that comes the original message, quoted as data in a fence the message cannot close.
// A notice's trailing autonomy stamp, which begins at StampSeparator, is left out of the quote.
// The instruction already applies the level.
//
// The package imports neither internal/creelcli, internal/orchroute nor internal/orchcli,
// so the routing rule and the creel wiring can import it.
package relayengine
