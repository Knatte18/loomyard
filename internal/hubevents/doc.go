// doc.go carries the package godoc for hubevents.

// Package hubevents owns the hub's event record: one rolling file in the Bolt checkout, one JSON line per event.
//
// A line is one event.
// It holds the time in UTC, a unique id, the machine and the actor.
// It also holds the event kind, what was done, why, and the entry's handle and slug when the event concerns one.
// The actor is a strand's full name or a lym program's name such as `<shortname>:DOBBY`.
// A call with no strand has the actor `operator`, and a run arbiter's own call the actor `arbiter`.
// A read keeps the keys of a line this binary does not know, and a rewrite writes them back.
//
// A run event the dobby or the driver sends the orch also carries three optional keys.
// `class` is its event class: hand-back, chase, run-notice, landing or lym-settle.
// `beam` is the worktree of the beam its run or agent serves.
// `delivery` is `wake` for a line that reached the orch at once,
// and `batched` for one left for the dobby's batched report, which lists it once per interval.
// BatchableClasses names the classes that may be batched; a hand-back and a chase always wake the orch.
// A line without the keys, as an older binary wrote it, reads with them empty.
//
// # Importance and digest.md
//
// Important marks the events the operator's digest keeps.
// It reads each event's kind, class and actor, so no writer sets a mark.
// Knock-offs, landings, run starts, refused releases and the starts and settlings of board actions are important.
// So is every stop or action lym or a cold agent settled alone.
// So is any other call the operator, the orch, an arbiter, a tackler, a piecer or a triage agent made.
// A settle and a board write are such calls;
// chases, run notices, report mails, Slack posts, config changes, triage mails and the writes of lym's programs are not.
// digest.md stands in the Bolt checkout's root beside the board's README.
// It lists the important events of the 24 hours up to the record's newest event, newest first, grouped by entry.
// Each event shows its actor and why.
// It is rendered from the record alone, never by an agent:
// every append and every replay renders it from the record it wrote, and commits it with the record.
// A report flush's event names the ids of the batched events it reported, worded and read back by this package.
//
// # Appends
//
// An append holds the board's write lock, the lock under which the board's sync stages and commits the Bolt's whole tree.
// It stamps each line's time under that lock, so a machine's lines stand in time order.
// It commits the record file and digest.md alone before the lock is released.
// Recorder.AppendHeld serves a caller that already holds the lock, as the board's write section does;
// Recorder.Append takes it with a bounded wait.
// The commit goes through fabricengine's commit of a given path list under a held lock,
// so it never waits on its caller's hold.
// The append then starts the Bolt's background pusher, so the line reaches origin and no verb waits for a push.
// A failed commit leaves the line for that pusher's sync.
// With git off, as BOARD_SKIP_GIT sets for the board, the line is written and nothing is committed.
//
// An append may find a line a day past `report.event_retention_days`.
// It then drops every line past that bound in the same write.
// A missing Bolt checkout or a lock still held when the wait runs out fails an append.
// A failed append is logged and never fails the verb that made the event.
// Recorder.Append also returns the failure for a caller that acts on it.
// The dobby does: it sends a batched event at once when its line was not recorded.
//
// A why is stored as one line: every run of whitespace in it, line breaks included, becomes one space.
// ConfigChangeDrafts words a program's rewrite of one config layer file as one event per key it changed,
// so each program that records a config rewrite words it the same way.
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
//
// # Replay
//
// Replayer is the Bolt replayer of the record and the web log, registered wherever the board's replayer is.
// It merges a diverged commit of either file by line id.
// The result is origin's lines, plus the commit's added lines, less the lines the commit pruned.
// The lines are ordered by time and then id, so two machines' appends never conflict.
// The replayer also claims digest.md, and renders it again from the merged record in place of the commit's copy.
//
// # Reads
//
// ReadSpan reads the events of a span, in time order, and the time the record starts at.
// The package is the record's sole parser and writer.
// Callers hand it the Bolt checkout as an absolute path (see PATTERN-cwd-resolution).
//
// The record holds what lym's verbs and programs report;
// a write made outside lym, such as a hand edit of the board, makes no line.
package hubevents
