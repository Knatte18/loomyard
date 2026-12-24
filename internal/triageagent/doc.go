// Package triageagent starts the triage agent and keeps its record.
// The agent is one cold session in its own window that bundles a triage line's notes into darn or motif tasks.
// It sets triage_skip on a note it leaves out, and releases the tasks it makes where its record opens that write.
//
// Start launches the agent through a Shuttle in the triage role, with its own stencil and one report file.
// The record bounds the strand's board writes from the first one.
// One record stands at a time, live or ended, so a hand-on a record owes is never overwritten.
//
// The record names the strand by GUID and full agent name, the starter and the line's level.
// It names the listed notes with their new and due marks, and whether the line was a sweep line.
// It names the start, the deadline, the attempt directory, the release flag and each note's waits.
// It is marked ended before the strand is stopped.
// The hand-on owed is recorded on it and marked mailed, and the record is removed once it is done.
// BoardListing wires the record into the board.
// The strand's board writes are refused once the record marks it ended or no longer stands.
//
// The caller tells every path and builds the Shuttle the agent runs through.
// Items words a line's notes for the prompt and for the lines to the orch alike.
// StartPayload and StartOutput are the start verb's payload and output.
package triageagent
