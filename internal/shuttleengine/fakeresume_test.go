// fakeresume_test.go implements the test engines that resume a session, name its holder or read its instructions.

package shuttleengine

import (
	"strings"
)

// resumeFakeEngine is a fakeEngine with the opt-in SessionResumer and TranscriptCarrier capabilities.
// It wraps a fake for resuming a session, so the plain fake keeps satisfying Engine alone.
// CheckResume and CarryTranscript each record their (sessionID, workdir).
// CheckResume returns the canned Warning and Err, and CarryTranscript the canned Copied and CarryErr.
type resumeFakeEngine struct {
	*fakeEngine

	Warning  string
	Err      error
	Copied   bool
	CarryErr error

	CheckResumeCalls []struct {
		SessionID string
		Workdir   string
	}
	CarryCalls []struct {
		SessionID string
		Workdir   string
	}
	// Order logs CarryTranscript, CheckResume and Prepare in call order, so a test can assert the sequence.
	Order []string
}

func (e *resumeFakeEngine) CarryTranscript(sessionID, workdir, runDir string) (bool, error) {
	e.Order = append(e.Order, "CarryTranscript")
	e.CarryCalls = append(e.CarryCalls, struct {
		SessionID string
		Workdir   string
	}{sessionID, workdir})
	return e.Copied, e.CarryErr
}

func (e *resumeFakeEngine) CheckResume(sessionID, workdir, runDir string) (string, error) {
	e.Order = append(e.Order, "CheckResume")
	e.CheckResumeCalls = append(e.CheckResumeCalls, struct {
		SessionID string
		Workdir   string
	}{sessionID, workdir})
	return e.Warning, e.Err
}

func (e *resumeFakeEngine) Prepare(runDir string, spec Spec, cfg Config) (Launch, error) {
	e.Order = append(e.Order, "Prepare")
	return e.fakeEngine.Prepare(runDir, spec, cfg)
}

var (
	_ SessionResumer    = (*resumeFakeEngine)(nil)
	_ TranscriptCarrier = (*resumeFakeEngine)(nil)
)

// instructionEngine is a test engine whose session signal parser reads each "PROMPT:<text>" line as a turn start.
// The turn start carries <text> as its instruction.
type instructionEngine struct {
	*fakeEngine
}

func (e instructionEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	var signals []SessionSignal
	for _, line := range strings.Split(string(data), "\n") {
		if text, ok := strings.CutPrefix(line, "PROMPT:"); ok {
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnStart, Instruction: text, Raw: []byte(line)})
		}
	}
	return signals, len(data)
}

// resumingInstructionEngine is a test engine that both resumes a session and reads turn starts as instructionEngine does.
type resumingInstructionEngine struct {
	*resumeFakeEngine
}

func (e resumingInstructionEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	return instructionEngine{}.ParseSessionSignals(data)
}

// resumableFakeEngine is a fakeEngine that can resume a session and name the process holding one.
// A session reads held by its heldSessions entry when it has one, and by holder otherwise; 0 is no process.
// CheckResume answers checkWarning and checkErr, and a failing holder lookup answers holderErr.
type resumableFakeEngine struct {
	*fakeEngine
	holder       int
	heldSessions map[string]int
	holderErr    error
	checkWarning string
	checkErr     error
}

func (e *resumableFakeEngine) CheckResume(string, string, string) (string, error) {
	return e.checkWarning, e.checkErr
}

func (e *resumableFakeEngine) SessionHolder(sessionID string) (int, bool, error) {
	if e.holderErr != nil {
		return 0, false, e.holderErr
	}
	pid, found := e.heldSessions[sessionID]
	if !found {
		pid = e.holder
	}
	return pid, pid != 0, nil
}

var (
	_ SessionResumer      = (*resumableFakeEngine)(nil)
	_ SessionHolderFinder = (*resumableFakeEngine)(nil)
)

// signalingFakeEngine is a resumableFakeEngine that reads events lines as session signals.
// SESSION_START is a session start, TURN_START is a turn start and a "STOP:" line is a turn end.
// A line may end in |<session id>.
type signalingFakeEngine struct{ *resumableFakeEngine }

func (e *signalingFakeEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	var signals []SessionSignal
	for _, line := range strings.Split(string(data), "\n") {
		line, sessionID, _ := strings.Cut(strings.TrimSpace(line), "|")
		switch {
		case line == "SESSION_START":
			signals = append(signals, SessionSignal{Kind: SessionSignalSessionStart, SessionID: sessionID})
		case line == "TURN_START":
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnStart, SessionID: sessionID})
		case strings.HasPrefix(line, "STOP:"):
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnEnd, SessionID: sessionID})
		}
	}
	return signals, len(data)
}

var _ SessionSignalParser = (*signalingFakeEngine)(nil)

// resumeSignalsEngine is a resumeFakeEngine that reads events lines the way readEngine does.
type resumeSignalsEngine struct{ *resumeFakeEngine }

func (e *resumeSignalsEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	return (&readEngine{}).ParseSessionSignals(data)
}

var _ SessionSignalParser = (*resumeSignalsEngine)(nil)

// heldSessionEngine is a resumeSignalsEngine with one session that a live process holds.
type heldSessionEngine struct {
	*resumeSignalsEngine
	held string
}

func (e *heldSessionEngine) SessionHolder(sessionID string) (int, bool, error) {
	if sessionID != e.held {
		return 0, false, nil
	}
	return 4242, true, nil
}

var _ SessionHolderFinder = (*heldSessionEngine)(nil)

// holderFakeEngine is a fakeEngine with the opt-in SessionHolderFinder capability, answering a fixed holder read.
type holderFakeEngine struct {
	*fakeEngine

	pid   int
	found bool
	err   error
}

func (e *holderFakeEngine) SessionHolder(string) (int, bool, error) {
	return e.pid, e.found, e.err
}

var _ SessionHolderFinder = (*holderFakeEngine)(nil)
