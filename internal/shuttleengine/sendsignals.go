// sendsignals.go holds the readings a verified send takes after its text goes out:
// the turn starts and session starts the events file holds past the send's offset,
// and the pane's reading of a command queued behind a running turn.

package shuttleengine

import (
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// turnStartedSince reports whether the events file holds a turn_start past byte offset.
// An engine that cannot parse session signals, or an unreadable events file, reports false.
func turnStartedSince(engine Engine, eventsPath string, offset int64) bool {
	return turnStartMatchedSince(engine, eventsPath, offset, func(SessionSignal) bool { return true })
}

// promptTurnStartedSince reports whether the events file holds a turn start past byte offset.
// Its instruction is promptLine, trimmed; a turn the operator or another send started never counts as the prompt's.
// An engine that cannot parse session signals, or an unreadable events file, reports false.
func promptTurnStartedSince(engine Engine, eventsPath string, offset int64, promptLine string) bool {
	return turnStartMatchedSince(engine, eventsPath, offset, promptTurnMatch(promptLine))
}

// promptTurnMatch accepts the turn start whose instruction is promptLine, trimmed.
func promptTurnMatch(promptLine string) func(SessionSignal) bool {
	instruction := strings.TrimSpace(promptLine)
	return func(signal SessionSignal) bool { return signal.Instruction == instruction }
}

// commandTurnStartedSince reports whether the events file holds a turn start past byte offset.
// Its instruction must be empty or command, trimmed.
// A provider records no instruction for a slash command it took as a prompt, and a turn an operator typed carries one.
// An engine that cannot parse session signals, or an unreadable events file, reports false.
func commandTurnStartedSince(engine Engine, eventsPath string, offset int64, command string) bool {
	instruction := strings.TrimSpace(command)
	return turnStartMatchedSince(engine, eventsPath, offset, func(signal SessionSignal) bool {
		return signal.Instruction == "" || signal.Instruction == instruction
	})
}

// turnStartMatchedSince reports whether the events file holds a turn start past byte offset that match accepts.
// An engine that cannot parse session signals, or an unreadable events file, reports false.
func turnStartMatchedSince(engine Engine, eventsPath string, offset int64, match func(SessionSignal) bool) bool {
	parser, ok := engine.(SessionSignalParser)
	if !ok {
		return false
	}
	data, err := os.ReadFile(eventsPath)
	if err != nil || offset > int64(len(data)) {
		return false
	}
	return turnStartMatchedIn(parser, data[offset:], match)
}

// turnStartMatchedIn reports whether events, the bytes of an events file, hold a turn start that match accepts.
func turnStartMatchedIn(parser SessionSignalParser, events []byte, match func(SessionSignal) bool) bool {
	signals, _ := parser.ParseSessionSignals(events)
	for _, signal := range signals {
		if signal.Kind == SessionSignalTurnStart && match(signal) {
			return true
		}
	}
	return false
}

// sessionStartedSince reports whether the events file holds a session-start signal of source past byte offset.
// An engine that cannot parse session signals, or an unreadable events file, reports false.
func sessionStartedSince(engine Engine, eventsPath string, offset int64, source SessionStartSource) bool {
	parser, ok := engine.(SessionSignalParser)
	if !ok {
		return false
	}
	data, err := os.ReadFile(eventsPath)
	if err != nil || offset > int64(len(data)) {
		return false
	}
	signals, _ := parser.ParseSessionSignals(data[offset:])
	for _, signal := range signals {
		if signal.Kind == SessionSignalSessionStart && signal.Source == source {
			return true
		}
	}
	return false
}

// commandQueued reports whether sc's pane shows command queued by the provider behind a running turn.
// Only an engine with QueuedInputReader reads it.
// A pasted command read so has not failed: the provider runs it once that turn ends.
// An engine without the reading, and a pane that cannot be captured, read as nothing queued.
func commandQueued(sc sendContext, command string) bool {
	reader, ok := sc.engine.(QueuedInputReader)
	if !ok {
		return false
	}
	capture, err := sc.reed.CapturePane(sc.guid)
	if err != nil || !reader.QueuedInput(capture, command) {
		return false
	}
	logger.Info("shuttle: the pasted command is queued behind a running turn, so the turn start past the paste is not its own", "strandGUID", sc.guid, "command", command)
	return true
}
