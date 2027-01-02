// turnendpoll.go reads what a run's events file gained since the last tick and classifies the newest turn end in it.
// It also holds the reads of turn starts, and of the offsets that order them against turn ends.

package shuttleengine

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/Knatte18/loomyard/internal/logger"
)

// pollEventsTick reads the events.jsonl bytes appended since run.offset and classifies them by the batch's last event.
// Bytes that fail to parse stay unconsumed, since discarding them could lose the run's only qualifying event.
// Parsed bytes are consumed whole, so no earlier event of the batch is reprocessed.
// When every output file exists the run is done, whatever the last event's Kind is.
// Otherwise the turn end is held, whatever its Kind:
// an EventStop or an EventAsk with output files missing returns a held turn end.
// It carries the event's message and the offset just past its line.
// An EventWaiting is the one Kind that is not held at once: the session waits on its own background work.
// The tick then returns the waiting turn end's expiry answer.
// That answer is nothing while the work is outstanding and the files are missing.
// An ungated run with an empty outstanding list and every output file present is done at once.
// When an output file is missing, a gated run whose outstanding list holds only shells is held at once.
// With every output file present, it keeps waiting when a turn start past the waiting turn end is already read.
// That turn start means the next turn is under way.
// Otherwise it returns the expiry's answer, and queues the shell nudge only while that answer is nothing.
// While a shell is inside the bound, the expiry answers nothing.
// Once every shell has been outstanding for the bound, it answers done, so the gate runs as at any turn end.
// A turn start read past a recorded waiting turn end clears it.
// So no expiry counts the run done in a turn already under way.
// A fork keeps the turn waiting however long it runs.
// Only the run's own deadline and the liveness check bound that wait, and lym reaps no shell.
// A hold never extends run.deadline, so a held run is bounded by its caller's own deadline and by the liveness check.
// Returns outcome == "" and a nil held turn end when there is nothing new to classify yet.
func (run *Run) pollEventsTick() (Outcome, *heldTurnEnd, error) {
	run.eventsRead = false
	run.turnStartRead = false
	run.turnStartSeen = false
	startOffset := run.offset
	data, newOffset, err := readEventsFrom(run.record().EventsPath, startOffset)
	if err != nil {
		return "", nil, err
	}
	if len(data) == 0 {
		return run.expiredTurnEnd()
	}

	events, err := run.engine.ParseEvents(data)
	if err != nil {
		return "", nil, err
	}
	run.offset = newOffset
	guardArmed := run.holdGuard
	turnStarts := turnStartOffsets(run.engine, data, startOffset)
	run.turnStartSeen = len(turnStarts) > 0
	if len(turnStarts) > 0 {
		run.holdGuard = false
		run.promptTurnStarted = true
	}
	// The reference is the held turn end on show; a held turn end this tick returns replaces it below.
	run.turnStartRead = run.wait.heldOffset > 0 && turnStartAfter(turnStarts, run.wait.heldOffset)
	if run.waitingTurnEnd != nil && turnStartAfter(turnStarts, run.waitingTurnEnd.offset) {
		// The next turn is under way, so the recorded waiting turn end no longer expires.
		// Its tasks stay in countedTasks for the run's record.
		if len(run.waitingTasks) > 0 {
			run.countedTasks = run.waitingTasks
		}
		run.waitingTasks, run.waitingTurnEnd = nil, nil
	}
	if len(events) == 0 {
		return run.expiredTurnEnd()
	}

	run.eventsRead = true
	run.countedTasks = nil
	last := events[len(events)-1]
	if last.Kind == EventWaiting {
		run.recordWaiting(last)
		run.waitingTurnEnd = &heldTurnEnd{message: last.Message, offset: offsetPastEvent(data, startOffset, newOffset, last), raw: last.Raw, background: len(last.Outstanding) > 0}
		if len(run.waitingTasks) == 0 && len(run.gate) == 0 && allOutputFilesExist(run.spec.OutputFiles) {
			return OutcomeDone, nil, nil
		}
		if len(run.gate) != 0 && shellsOnly(run.waitingTasks) {
			held := run.waitingTurnEnd
			if allOutputFilesExist(run.spec.OutputFiles) {
				if turnStartAfter(turnStarts, held.offset) {
					// The next turn is already under way, so the shell is neither named nor waited on.
					run.countedTasks, run.waitingTasks, run.waitingTurnEnd = run.waitingTasks, nil, nil
					return "", nil, nil
				}
				// The shell may hold a commit or a gate run whose result the session never read, so Done waits on it up to the bound.
				// A turn end that counts Done here is not nudged: the line would claim the run is not done.
				outcome, _, err := run.expiredTurnEnd()
				if outcome == "" {
					run.queueShellNudge()
				}
				return outcome, nil, err
			}
			// A shell is no work product, so the turn end is held as a plain one.
			run.countedTasks, run.waitingTasks = run.waitingTasks, nil
			run.turnStartRead = turnStartAfter(turnStarts, held.offset)
			return "", held, nil
		}
		return run.expiredTurnEnd()
	}
	run.waitingTasks = nil
	run.waitingTurnEnd = nil
	if allOutputFilesExist(run.spec.OutputFiles) {
		return OutcomeDone, nil, nil
	}
	held := &heldTurnEnd{message: last.Message, offset: offsetPastEvent(data, startOffset, newOffset, last), raw: last.Raw}
	if guardArmed && !slices.ContainsFunc(turnStarts, func(start int64) bool { return start < held.offset }) {
		logger.Warn("shuttle: turn end before the prompt's turn start; not held", "strandGUID", run.record().StrandGUID, "offset", held.offset, "lastAssistantMessage", held.message)
		return "", nil, nil
	}
	run.turnStartRead = turnStartAfter(turnStarts, held.offset)
	return "", held, nil
}

// turnStartAfter reports whether any of the turn-start offsets lies past offset.
func turnStartAfter(turnStarts []int64, offset int64) bool {
	return slices.ContainsFunc(turnStarts, func(start int64) bool { return start > offset })
}

// armHoldGuard sets the hold guard for a wait from the events file as it stands.
// A turn start before the prompt offset proves the provider writes turn starts for typed turns, so the guard arms;
// a turn start from the prompt offset up to the run's read offset lifts it at once;
// a wait attached past the prompt's turn start sees that turn start.
// An engine that does not parse session signals and a zero prompt offset leave the guard off.
// So do a file with no turn start before the prompt offset and an unreadable file.
func (run *Run) armHoldGuard() {
	run.holdGuard, run.promptTurnStarted = false, false
	promptOffset := run.record().PromptOffset
	if promptOffset <= 0 {
		return
	}
	data, _, err := readEventsFrom(run.record().EventsPath, 0)
	if err != nil {
		return
	}
	promptOffset = min(promptOffset, int64(len(data)))
	if len(turnStartOffsets(run.engine, data[:promptOffset], 0)) == 0 {
		return
	}
	run.holdGuard = true
	if end := min(max(run.offset, promptOffset), int64(len(data))); len(turnStartOffsets(run.engine, data[promptOffset:end], promptOffset)) > 0 {
		run.holdGuard, run.promptTurnStarted = false, true
	}
}

// turnStartOffsets returns the events-file offset just past the line of each turn start the engine reads from data.
// The offsets are in file order.
// data is the slice of the events file that begins at startOffset.
// An engine that does not parse session signals reads none.
func turnStartOffsets(engine Engine, data []byte, startOffset int64) []int64 {
	starts := positionedTurnStarts(engine, data, startOffset)
	offsets := make([]int64, len(starts))
	for i, start := range starts {
		offsets[i] = start.end
	}
	return offsets
}

// positionedTurnStart is one turn start read from an events file, with the offset just past its line.
type positionedTurnStart struct {
	signal SessionSignal
	end    int64
}

// positionedTurnStarts returns each turn start the engine reads from data, in file order.
// Each carries the events-file offset just past its line.
// data is the slice of the events file that begins at startOffset.
// An engine that does not parse session signals reads none.
func positionedTurnStarts(engine Engine, data []byte, startOffset int64) []positionedTurnStart {
	parser, ok := engine.(SessionSignalParser)
	if !ok {
		return nil
	}
	signals, _ := parser.ParseSessionSignals(data)
	var starts []positionedTurnStart
	searchFrom := 0
	for _, signal := range signals {
		at := bytes.Index(data[searchFrom:], signal.Raw)
		if at < 0 || len(signal.Raw) == 0 {
			continue
		}
		end := searchFrom + at + len(signal.Raw)
		if newline := bytes.IndexByte(data[end:], '\n'); newline >= 0 {
			end += newline + 1
		}
		searchFrom = end
		if signal.Kind == SessionSignalTurnStart {
			starts = append(starts, positionedTurnStart{signal: signal, end: startOffset + int64(end)})
		}
	}
	return starts
}

// offsetPastEvent returns the events-file offset just past the line ev was parsed from.
// It takes the batch's data, its start offset and the offset past the whole batch.
// An event whose Raw line is not found in the batch resolves to the batch's end.
func offsetPastEvent(data []byte, startOffset, batchEnd int64, ev Event) int64 {
	at := bytes.LastIndex(data, ev.Raw)
	if at < 0 || len(ev.Raw) == 0 {
		return batchEnd
	}
	end := at + len(ev.Raw)
	if newline := bytes.IndexByte(data[end:], '\n'); newline >= 0 {
		end += newline + 1
	}
	return startOffset + int64(end)
}

// readEventsFrom reads path from byte offset onward, returning the bytes up to the last complete line.
// A partial trailing line is left unconsumed.
func readEventsFrom(path string, offset int64) ([]byte, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, offset, nil
		}
		return nil, offset, fmt.Errorf("open events file: %w", err)
	}
	defer f.Close()

	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, offset, fmt.Errorf("seek events file: %w", err)
	}
	buf, err := io.ReadAll(f)
	if err != nil {
		return nil, offset, fmt.Errorf("read events file: %w", err)
	}
	if len(buf) == 0 {
		return nil, offset, nil
	}

	lastNL := bytes.LastIndexByte(buf, '\n')
	if lastNL == -1 {
		return nil, offset, nil
	}

	consumed := buf[:lastNL+1]
	return consumed, offset + int64(len(consumed)), nil
}
