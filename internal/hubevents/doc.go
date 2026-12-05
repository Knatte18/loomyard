// doc.go carries the package godoc for hubevents.

// Package hubevents owns the hub's event record: one rolling file in the Bolt checkout, one JSON line per event.
//
// A line is one event.
// It holds the time in UTC, a unique id, the machine and the actor.
// It also holds the event kind, what was done, why, and the entry's handle and slug when the event concerns one.
// The actor is a strand's full name or a lym program's name such as `<shortname>:DOBBY`.
// A call with no strand has the actor `operator`.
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
// # Appends
//
// An append holds the board's write lock, the lock under which the board's sync stages and commits the Bolt's whole tree.
// It stamps each line's time under that lock, so a machine's lines stand in time order.
// It commits the record file alone before the lock is released.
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
// # Replay
//
// Replayer is the record's Bolt replayer, registered wherever the board's replayer is.
// It merges a diverged commit by line id.
// The result is origin's lines, plus the commit's added lines, less the lines the commit pruned.
// The lines are ordered by time and then id, so two machines' appends never conflict.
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
