// Package intakeagent starts the intake agent and keeps its record and that of the issues waiting for vetting.
// The agent is one cold session in its own window that takes the hub repository's open issues onto the board.
//
// Start launches the agent in the role `intake`, with its own stencil, one report file,
// and a time limit that Deadline moves later by the strand's waits at usage limits.
// The agent takes each issue to one of four outcomes:
// a new note, a fold into a note, a close as noise or a close as already fixed.
// It leaves an issue an outsider wrote to open and off the board, to wait for the operator's vetting.
// It ends its report with the line `done` and sends no message.
// Conclude ends the agent of the record it is given: it stops the strand, reads the report and clears the record.
// It leaves an agent started since that record was read.
// ReadReport reads a report without ending the agent, so it can be acted on before the record clears.
//
// The record stands from the start until the conclusion.
// It names the strand by GUID and full agent name, the start time, the report path and the starter,
// and the issues the agent works, each with whether any read during the strand's life saw an outsider's text.
// It bounds the strand's board writes and keeps an issue that waits for vetting out of them.
// Every read the strand makes writes its verdicts into it through RecordVerdicts before the strand sees any issue text.
//
// The waiting record outlives the agent.
// It holds, for each issue that waits for vetting, the earliest time a reading by the operator counts from,
// and the time an import of it was refused for an edit.
// NameWaiting sets the first when the issue is first named as waiting.
// RecordRefusal sets the second, and ReadingTimes reads both.
// A text edited since a reading's time may differ from the one the operator read.
// The record is a cache: with none, no time is known, and any edit counts as later than the reading.
//
// The caller tells every path, the records' and the report directory's, and builds the shuttle the agent runs through.
// IsStrand reports whether a session is the intake agent's,
// and BoardListing gives a reader of the record's listing that bounds the strand's board writes.
//
// FloodThreshold caps the issues waiting for vetting that one start takes.
// WaitingSummary names such issues, by count and first numbers once there are more than a few.
package intakeagent
