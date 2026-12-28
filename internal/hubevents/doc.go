// doc.go carries the package godoc for hubevents.

// Package hubevents owns the hub's event record: one rolling file in the Bolt checkout, one JSON line per event.
//
// A line holds the time in UTC, a unique id, the machine and the actor.
// It also holds the event kind, what was done, why, and the entry's handle and slug when the event concerns one.
// The actor is a strand's full name or a lym program's name such as `<shortname>:DOBBY`.
// A call with no strand has the actor `operator`, and a run arbiter's own call the actor `arbiter`.
// A read keeps the keys of a line this binary does not know, and a rewrite writes them back.
//
// A run event sent to the orch also carries three optional keys.
// `class` is its event class: hand-back, chase, run-notice, landing or lym-settle.
// `beam` is the worktree of the beam its run or agent serves.
// `delivery` is `wake` for a line that reached the orch at once,
// and `batched` for one left for the dobby's periodic batched report.
// BatchableClasses names the classes that may be batched; a hand-back and a chase always wake the orch.
// A line without the keys, as an older binary wrote it, reads with them empty.
//
// # Importance and digest.md
//
// Important marks the events the operator's digest keeps.
// Importance follows from an event's kind, class and actor, so no writer sets a mark.
// Knock-offs, landings, run starts, refused releases and the starts and settlings of board actions are important.
// So is every stop or action lym or a cold agent settled alone.
// So is any other call the operator, the orch, an arbiter, a tackler, a piecer or a triage agent made.
// A settle and a board write are such calls;
// chases, run notices, report mails, Slack posts, config changes, triage mails and the writes of lym's programs are not.
// digest.md stands in the Bolt checkout's root beside the board's README.
// It lists the important events of the DigestWindow up to the record's newest event, newest first, grouped by entry.
// Each event shows its actor and why.
// It is rendered from the record alone, never by an agent,
// on every append and every replay, and committed with the record.
// A report flush's event names the ids of the batched events it reported, worded and read back by this package.
//
// # Where an event is written
//
// An event is written where the change it reports is made, so no caller can forget it.
// The board's write section writes it for every board write that changes an entry,
// and the board's pulls and pushes for a replay's losses.
// Any other verb or program writes it at the one call site that makes the change.
// A run's own status writes make no event: Board.SetRunStatus and the pulled writes outside the write section.
// A config change is one event per changed key, written by the program that rewrote the file, never by configengine.
// A program with no strand of its own, such as a dobby or hubreconcile, names itself as the actor.
// Review alone holds these rules.
//
// A verb that writes an event takes an optional why.
// It is a `why` key in a board verb's payload, `--rationale` on `lym loom decision add`, and `--why` elsewhere.
// The why stands on the event and nowhere else, and a call without one records an empty why.
//
// # Appends
//
// An append holds the board's write lock, so a machine's lines stand in time order.
// It commits the record file and digest.md alone before the lock is released.
// Recorder.AppendHeld serves a caller that already holds the lock, and never waits on that hold;
// Recorder.Append takes it with a bounded wait.
// The line is pushed to origin in the background, so no verb waits for a push.
// A line whose commit failed is left for that background sync.
// With git off, as BOARD_SKIP_GIT sets for the board, the line is written and nothing is committed.
// With git on, an append to an uncommitted file fails while files of an unfinished branch move are uncommitted.
// The file may be cut short.
//
// An append that finds a line a day past `report.event_retention_days` drops every line past that bound.
// A failed append is logged and never fails the verb that made the event.
// Recorder.Append also returns the failure for a caller that acts on it.
//
// A why is stored as one line: every run of whitespace in it, line breaks included, becomes one space.
// ConfigChangeDrafts words a program's rewrite of one config layer file as one event per key it changed,
// so every record of a config rewrite is worded the same way.
// An event of the machine or local layer names the key and layer but no value.
// Those layers stay off git, and the record is pushed.
//
// # The web log
//
// The web log stands beside the event record in the same directory.
// It holds one line per web search or page fetch an agent asked for.
// A line has the event's form, its kind KindWebSearch or KindWebFetch and its what the query or the URL.
// Its actor is the asking session's strand, its slug the task the strand serves,
// and its session key the provider's own id of the session.
// Recorder.AppendWeb appends it under the board's write lock and prunes it by the same retention bound.
// It commits the web log alone, and no digest reads it.
// Keeping it out of the event record keeps every reader of the record and digest.md free of web traffic.
// An engine's before-tool hook writes it by running `lym shuttle hook-web` in the background.
// The call so never waits on the log, and a failed append never blocks it: the hook is a log, never a barrier.
//
// # Replay
//
// Replayer is the Bolt replayer of the record and the web log.
// It merges a diverged commit of either file by line id.
// The result is origin's lines, plus the commit's added lines, less the lines the commit pruned.
// The lines are ordered by time and then id, so two machines' appends never conflict.
// The replayer also renders digest.md again from the merged record, in place of the commit's copy.
// It is registered wherever the board's replayer is.
// The clocks of a hub's machines may differ: the record orders by each line's own time and corrects no skew.
//
// # Reads
//
// ReadSpan reads the events of a span, in time order, and the time the record starts at.
// The package is the record's sole parser and writer.
// Callers hand it the Bolt checkout as an absolute path (see PATTERN-cwd-resolution).
//
// The record holds what lym's verbs and programs report;
// a write made outside lym, such as a hand edit of the board, makes no line.
// Event text may quote an outsider's issue: the record is data for the operator, and no agent acts on it.
package hubevents
