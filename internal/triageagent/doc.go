// Package triageagent starts the triage agent and keeps its record.
// The agent is one cold session in its own window that bundles a triage line's notes into darn or motif tasks.
// It sets triage_skip on a note it leaves out, and releases the tasks it makes where its record opens that write.
//
// Start launches the agent through a Shuttle in the triage role, with its own stencil and one report file.
// It writes the record under the record's lock, held from before the launch,
// so the board bounds the strand's writes from its first one.
// It refuses while any record stands, live or ended, so a hand-on a record owes is never overwritten.
//
// The record names the strand by GUID and full agent name, the starter and the line's level.
// It names the listed notes with their new and due marks, and whether the line was a sweep line.
// It names the start, the deadline, the attempt directory, the release flag and each note's waits.
// Its concluder marks it ended before it stops the strand.
// The concluder records the hand-on owed on it, marks the hand-on mailed and removes the record once it is done.
// BoardListing wires the record into the board.
// The board refuses the strand's writes once the record marks it ended or no longer stands.
//
// The caller tells every path and builds the Shuttle the agent runs through.
// Items words a line's notes for the prompt and for the lines to the orch alike.
// StartPayload and StartOutput are the start verb's payload and output, shared with the callers that run it as a child.
package triageagent
