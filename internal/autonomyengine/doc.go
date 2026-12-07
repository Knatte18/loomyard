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
// The relay record maps each forwarded question's id to its original.
// It also lists the mailbox messages sent on whose read is not yet acknowledged, so a message is never forwarded twice.
// It survives a restart, so the orch's answer is relayed whenever it arrives.
// The module relays the answer to the original's asker as a reply signed as the module.
// The reply holds an instruction naming the orch as the answer's author, and under it the answer quoted as data.
// An original that is settled, moved to the orch or gone takes no reply, and the answer is dropped.
// Only the instruction is the module's text: a quoted message and a relayed answer are data under it.
//
// Tick also releases the draft tasks under the module's worktree where the release-draft row gives lym the release.
// It skips a parked draft.
// A task of a project other than a done project or a beam goes only through its project.
// The project goes once every draft member qualifies.
// Before each release it writes the task's depends_on.
// That adds every task sharing one of its module labels that runs or stands released.
// It also adds each such task the tick releases ahead of it, and leaves out one that already waits on it.
// It reads the board again before it writes, so an edge added meanwhile stays and a parked or started draft waits.
// It drops a release the board refuses, and mails the orch one `released` line per release.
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
// The package declares the module's sender, its directory, its tick record and its relay record.
//
// Sender names the module's program.
// That is `<shortname>:AUTONOMY` for the prime's dobby and `<shortname>:<slug>:AUTONOMY` for a beam's.
// Paths holds the files under the module's directory, a never-tracked cache that a fresh machine starts without:
// the tick record, the relay record and the forwards directory.
// The tick record holds the time of the module's last tick whose mailbox read succeeded.
// It is fresh while younger than StaleAfter.
// A reader that routes to the module, or that holds off a fallback, reads it so.
// A dead or stuck module leaves its record stale, and what would have gone to it goes to the orch.
//
// An Item is one thing the module takes, of one Kind, and a kind's settlement row gives its verdict.
// The module mails the orch a line that names a forward file under Paths' forwards directory.
// The file opens with one line naming the item's kind and verdict, which a test reads.
// Under it comes the instruction, built from a verdict stencil and a kind stencil read at call time.
// Under that comes the original message, quoted as data in a fence the message cannot close.
// A notice's trailing autonomy stamp, which begins at StampSeparator, is left out of the quote.
// The instruction already applies the level.
//
// The package imports neither internal/creelcli, internal/orchroute nor internal/orchcli,
// so the routing rule and the creel wiring can import it.
package autonomyengine
