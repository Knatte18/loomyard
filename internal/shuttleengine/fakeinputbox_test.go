// fakeinputbox_test.go implements the test engines that script how a pane reads before and after a send:
// idle or busy, its input box, an open picker, and the session commands typed into it.

package shuttleengine

import (
	"strings"
	"time"
)

// idleEngine is a test engine that reads a capture as idle when it starts with "IDLE".
// A test sets StartupScript to StartupReady for the pane to classify ready.
type idleEngine struct {
	sessionFakeEngine
}

func (e *idleEngine) IdleSession(capture string) bool { return strings.HasPrefix(capture, "IDLE") }

// readinessEngine is a test engine that reads its input box from the capture and has a scripted PaneTooShort.
// The input box is the text after the last caret "❯ " of a capture, and a capture with no caret shows no box.
type readinessEngine struct {
	idleEngine
	tooShort bool
}

func (e *readinessEngine) PaneTooShort(string) bool { return e.tooShort }

func (e *readinessEngine) InputBoxText(capture string) (string, bool) {
	caret := strings.LastIndex(capture, "❯ ")
	if caret < 0 {
		return "", false
	}
	return strings.TrimSpace(capture[caret+len("❯ "):]), true
}

// pickerEngine is a test engine with the RewindPickerReader capability:
// a capture shows the picker when it contains "REWIND-PICKER".
type pickerEngine struct {
	readinessEngine
}

func (e *pickerEngine) RewindPicker(capture string) bool {
	return strings.Contains(capture, "REWIND-PICKER")
}

// dismissPickerEngine is a test engine with the DismissiblePickerReader capability:
// a capture shows the picker when it contains "COMPACT-PICKER", and Escape closes it.
type dismissPickerEngine struct {
	readinessEngine
}

func (e *dismissPickerEngine) DismissiblePicker(capture string) (string, []PaneInput, bool) {
	if !strings.Contains(capture, "COMPACT-PICKER") {
		return "", nil, false
	}
	return "compact", []PaneInput{{Key: "Escape"}}, true
}

var (
	_ RewindPickerReader      = (*pickerEngine)(nil)
	_ DismissiblePickerReader = (*dismissPickerEngine)(nil)
)

// guardedDismissPickerEngine is a test engine with the InterruptGuard capability:
// a capture shows a running turn when it contains "RUNNING", and InterruptSettle returns settle.
type guardedDismissPickerEngine struct {
	dismissPickerEngine

	settle time.Duration
}

func (e *guardedDismissPickerEngine) RunningTurn(capture string) bool {
	return strings.Contains(capture, "RUNNING")
}

func (e *guardedDismissPickerEngine) InterruptSettle() time.Duration { return e.settle }

var _ InterruptGuard = (*guardedDismissPickerEngine)(nil)

// styledReadinessEngine is a test engine that reads a styled capture with its ~…~ spans blanked.
type styledReadinessEngine struct {
	*readinessEngine
}

func (e *styledReadinessEngine) PlainBoxCapture(styled string) string {
	return blankMarkedSpans(styled)
}

// boxLosingStyledEngine is a test engine whose styled box read loses the input box the plain capture shows.
// A styled capture whose parse drops a rule line loses the box the same way.
type boxLosingStyledEngine struct {
	*readinessEngine
}

func (e *boxLosingStyledEngine) PlainBoxCapture(string) string {
	return "no box here"
}

// guardedReadinessEngine is a test engine with the InterruptGuard capability:
// a capture shows a running turn when it contains "RUNNING".
type guardedReadinessEngine struct {
	*readinessEngine
}

func (e *guardedReadinessEngine) RunningTurn(capture string) bool {
	return strings.Contains(capture, "RUNNING")
}

func (e *guardedReadinessEngine) InterruptSettle() time.Duration { return 0 }

var _ InterruptGuard = (*guardedReadinessEngine)(nil)

// scriptedPasteEngine is a clearableBoxEngine answering PasteSubmits from pasteSubmits.
type scriptedPasteEngine struct {
	*clearableBoxEngine

	pasteSubmits bool
}

func (e *scriptedPasteEngine) PasteSubmits() bool { return e.pasteSubmits }

// remoteControlReadingEngine is a fake engine whose remote-control connections come from a scripted record.
type remoteControlReadingEngine struct {
	*fakeEngine
	*remoteControlRecord
}

// remoteControlPasteEngine is the slash paste engine with a scripted record of remote-control connections.
type remoteControlPasteEngine struct {
	*slashPasteEngine
	*remoteControlRecord
}

// inputBoxAnswer is one scripted InputBoxText reading.
type inputBoxAnswer struct {
	text string
	ok   bool
}

// inputBoxEngine is a fakeEngine whose input box answers from a scripted queue.
// The queue is consumed FIFO and its last answer sticks.
type inputBoxEngine struct {
	*fakeEngine
	boxes  []inputBoxAnswer
	settle time.Duration
}

func (e *inputBoxEngine) InputBoxText(string) (string, bool) {
	answer := e.boxes[0]
	if len(e.boxes) > 1 {
		e.boxes = e.boxes[1:]
	}
	return answer.text, answer.ok
}

func (e *inputBoxEngine) SubmitSettle() time.Duration { return e.settle }

// clearableBoxEngine is an input-box engine with a scripted InputBoxClearer.
// It also has session signals and a session prober.
// A capture is idle when it starts with "IDLE".
// "START" is a turn start and "STOP:<message>" a turn end.
// "SESSIONSTART" or "SESSIONSTART:<source>" is a session start with that source.
// Interrupt and progress readings are those the test sets, for every turn start.
type clearableBoxEngine struct {
	*inputBoxEngine

	interrupted bool
	progress    TurnProgress
}

func (e *clearableBoxEngine) TurnStartProgress(SessionSignal) TurnProgress { return e.progress }

func (e *clearableBoxEngine) ProcessLiveness(string) Liveness { return LivenessUnproven }
func (e *clearableBoxEngine) TurnStartInterrupt(SessionSignal) (time.Time, bool) {
	return time.Time{}, e.interrupted
}

func (e *clearableBoxEngine) IdleSession(capture string) bool {
	return strings.HasPrefix(capture, "IDLE")
}
func (e *clearableBoxEngine) ClearInputSequence() []PaneInput { return []PaneInput{{Key: "C-u"}} }
func (e *clearableBoxEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	var signals []SessionSignal
	for _, line := range strings.Split(string(data), "\n") {
		switch trimmed := strings.TrimSpace(line); {
		case trimmed == "START":
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnStart})
		case trimmed == "APIERR":
			signals = append(signals, SessionSignal{Kind: SessionSignalAPIErrorTurnEnd})
		case strings.HasPrefix(trimmed, "STOP:"):
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnEnd})
		case strings.HasPrefix(trimmed, "SESSIONSTART"):
			source := SessionStartSource(strings.TrimPrefix(strings.TrimPrefix(trimmed, "SESSIONSTART"), ":"))
			signals = append(signals, SessionSignal{Kind: SessionSignalSessionStart, Source: source})
		}
	}
	return signals, len(data)
}

var (
	_ SessionProber       = (*clearableBoxEngine)(nil)
	_ InputBoxClearer     = (*clearableBoxEngine)(nil)
	_ SessionSignalParser = (*clearableBoxEngine)(nil)
	_ TurnProgressReader  = (*clearableBoxEngine)(nil)
)

// cyclerEngine is a fakeEngine with a scripted idle reading and a compact command that records its focus.
type cyclerEngine struct {
	fakeEngine
	idle     bool
	tooShort bool
	captures []string
	foci     []string
}

// readyCyclerEngine returns a cyclerEngine whose pane starts ready and reads idle.
func readyCyclerEngine() *cyclerEngine {
	return &cyclerEngine{fakeEngine: fakeEngine{StartupScript: []StartupState{StartupReady}}, idle: true}
}

func (e *cyclerEngine) IdleSession(capture string) bool {
	e.captures = append(e.captures, capture)
	return e.idle
}
func (e *cyclerEngine) PaneTooShort(string) bool { return e.tooShort }
func (e *cyclerEngine) CompactSessionSequence(focus string) []PaneInput {
	e.foci = append(e.foci, focus)
	return []PaneInput{{Text: "/compact " + focus, Submit: true}}
}

// slashPasteEngine is a scriptedPasteEngine whose session commands are one slash-command line each.
type slashPasteEngine struct {
	*scriptedPasteEngine
}

func (e *slashPasteEngine) ProcessLiveness(string) Liveness { return LivenessAlive }

// ParseSessionSignals adds the "SESSIONSTART:<source>" and "START:<text>" lines after the scripted engine's own.
// A "START:<text>" line is a turn start carrying <text> as its instruction.
func (e *slashPasteEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	signals, end := e.scriptedPasteEngine.ParseSessionSignals(data)
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if source, found := strings.CutPrefix(trimmed, "SESSIONSTART:"); found {
			signals = append(signals, SessionSignal{Kind: SessionSignalSessionStart, Source: SessionStartSource(source)})
		}
		if instruction, found := strings.CutPrefix(trimmed, "START:"); found {
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnStart, Instruction: instruction})
		}
	}
	return signals, end
}

// QueuedInput reads a capture ending "QUEUED <command>" as a pane showing command queued behind a running turn.
func (e *slashPasteEngine) QueuedInput(capture, command string) bool {
	return strings.HasSuffix(capture, "QUEUED "+command)
}

func (e *slashPasteEngine) ClearSessionSequence() []PaneInput {
	return []PaneInput{{Text: "/clear", Submit: true}}
}

func (e *slashPasteEngine) ReloadPluginsSequence() []PaneInput {
	return []PaneInput{{Text: "/reload-plugins", Submit: true}}
}

func (e *slashPasteEngine) RemoteControlSequence(name string) []PaneInput {
	return []PaneInput{{Text: "/remote-control " + name, Submit: true}}
}

func (e *slashPasteEngine) CompactSessionSequence(focus string) []PaneInput {
	return []PaneInput{{Text: "/compact " + focus, Submit: true}}
}

// clearlessPasteEngine is an engine with no InputBoxClearer and no SessionSignalParser.
// Of the optional capabilities of the engine it wraps, it offers RemoteController alone.
type clearlessPasteEngine struct {
	bareEngine
	rig *slashPasteEngine
}

func (e clearlessPasteEngine) RemoteControlSequence(name string) []PaneInput {
	return e.rig.RemoteControlSequence(name)
}

// parserlessPasteEngine is an engine with no SessionSignalParser.
// Of the optional capabilities of the engine it wraps, it offers InputBoxClearer and RemoteController.
type parserlessPasteEngine struct {
	clearlessPasteEngine
}

func (e parserlessPasteEngine) ClearInputSequence() []PaneInput { return e.rig.ClearInputSequence() }

var (
	_ RemoteController = clearlessPasteEngine{}
	_ InputBoxClearer  = parserlessPasteEngine{}
)

// noInputBoxStep is one change a test makes to the pane and the events file once the clock reaches at.
// picker replaces the pane's picker, so an empty one shows the input box.
// line is appended to the events file when non-empty.
type noInputBoxStep struct {
	at     time.Duration
	picker string
	line   string
}
