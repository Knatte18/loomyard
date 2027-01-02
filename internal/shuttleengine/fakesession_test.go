// fakesession_test.go implements the test doubles that script what a session reports:
// its signals, liveness, activity, usage, outstanding work and awaited replies.

package shuttleengine

import (
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// sessionFakeEngine is a test engine that parses session signals and answers liveness, interrupts, activity, progress.
// ParseSessionSignals reads "START" as a turn start and "START:<text>" as one carrying <text> as its instruction.
// "APIERR" and "APIERR:<text>" are API-error turn ends, the second carrying <text> as its error.
// "REJECT:<text>" is such a turn end marked ModelRejected.
// "STOP:<message>" is a turn end, and "WAIT:<message>" is a turn end carrying outstanding.
// "ASK" is an ask, and "SESSIONSTART" or "SESSIONSTART:<source>" is a session start with that source.
// "SESSIONEND:<reason>" is a session end that ends the process unless its reason is "clear".
// Every signal names session-1, and the read consumes through the last complete line.
// Liveness, interrupt and progress readings are those the test sets, for every session id and turn start.
// A turn end reads as an API error when its line is apiErrorLine, and as usage-limited when it is usageLimitLine.
// With usageLimitLanded set, such a line reads as limited only once it reports true.
// With markEvents set, ParseSessionSignals also reads "@<RFC 3339 time>" as the stamp of the next line.
// It sets Event, with that time, on "STOP:", "WAIT:" and "ASK:<message>" lines the event parser yields events from.
// It also sets it on "MARK", a turn end the event parser yields no event from.
// A read then stops before a trailing run of stamp lines with no payload after them.
type sessionFakeEngine struct {
	waitingEngine

	liveness       Liveness
	interrupted    bool
	apiErrorLine   string
	usageLimitLine string
	// usageLimitLanded reports whether what the usage-limit reading is taken from has been written.
	usageLimitLanded func() bool
	progress         TurnProgress
	markEvents       bool
}

func (e *sessionFakeEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	end := strings.LastIndexByte(string(data), '\n') + 1
	var signals []SessionSignal
	var stamp time.Time
	// stampRunStart is the offset of the earliest line of the trailing run of stamp lines.
	// It equals end when the data does not finish with a stamp line.
	stampRunStart := end
	offset := 0
	for _, line := range strings.Split(string(data[:end]), "\n") {
		lineStart := offset
		offset += len(line) + 1
		trimmed := strings.TrimSpace(line)
		if e.markEvents {
			if text, isStamp := strings.CutPrefix(trimmed, "@"); isStamp {
				if stampRunStart == end {
					stampRunStart = lineStart
				}
				stamp, _ = time.Parse(time.RFC3339, text)
				continue
			}
			if trimmed != "" {
				stampRunStart = end
			}
		}
		signal := SessionSignal{SessionID: "session-1", Raw: []byte(trimmed)}
		if e.markEvents {
			signal.At = stamp
			stamp = time.Time{}
		}
		switch {
		case e.markEvents && trimmed == "MARK":
			signal.Kind = SessionSignalTurnEnd
			signal.Event = true
		case e.markEvents && strings.HasPrefix(trimmed, "ASK:"):
			signal.Kind = SessionSignalAsk
			signal.Event = true
		case trimmed == "START":
			signal.Kind = SessionSignalTurnStart
		case strings.HasPrefix(trimmed, "START:"):
			signal.Kind = SessionSignalTurnStart
			signal.Instruction = strings.TrimPrefix(trimmed, "START:")
		case trimmed == "APIERR":
			signal.Kind = SessionSignalAPIErrorTurnEnd
		case strings.HasPrefix(trimmed, "APIERR:"):
			signal.Kind = SessionSignalAPIErrorTurnEnd
			signal.ErrorText = strings.TrimPrefix(trimmed, "APIERR:")
		case strings.HasPrefix(trimmed, "REJECT:"):
			signal.Kind = SessionSignalAPIErrorTurnEnd
			signal.ErrorText = strings.TrimPrefix(trimmed, "REJECT:")
			signal.ModelRejected = true
		case trimmed == "ASK":
			signal.Kind = SessionSignalAsk
		case strings.HasPrefix(trimmed, "SESSIONSTART"):
			signal.Kind = SessionSignalSessionStart
			signal.Source = SessionStartSource(strings.TrimPrefix(strings.TrimPrefix(trimmed, "SESSIONSTART"), ":"))
		case strings.HasPrefix(trimmed, "SESSIONEND:"):
			signal.Kind = SessionSignalSessionEnd
			signal.Reason = strings.TrimPrefix(trimmed, "SESSIONEND:")
			signal.EndsProcess = signal.Reason != "clear"
		case strings.HasPrefix(trimmed, "STOP:"):
			signal.Kind = SessionSignalTurnEnd
			signal.Event = e.markEvents
		case strings.HasPrefix(trimmed, "WAIT:"):
			signal.Kind = SessionSignalTurnEnd
			signal.Outstanding = e.outstanding
			signal.Event = e.markEvents
		default:
			continue
		}
		signals = append(signals, signal)
	}
	return signals, stampRunStart
}

func (e *sessionFakeEngine) ProcessLiveness(string) Liveness { return e.liveness }

func (e *sessionFakeEngine) TurnStartInterrupt(SessionSignal) (time.Time, bool) {
	return time.Time{}, e.interrupted
}

func (e *sessionFakeEngine) TurnStartProgress(SessionSignal) TurnProgress { return e.progress }

func (e *sessionFakeEngine) TurnEndActivity(turnEnd Event) TurnEndActivity {
	if e.apiErrorLine == "" || string(turnEnd.Raw) != e.apiErrorLine {
		return TurnEndActivity{}
	}
	return TurnEndActivity{APIError: true, APIErrorText: "overloaded"}
}

func (e *sessionFakeEngine) TurnEndUsageLimited(turnEnd Event) bool {
	if e.usageLimitLine == "" || strings.TrimSpace(string(turnEnd.Raw)) != e.usageLimitLine {
		return false
	}
	return e.usageLimitLanded == nil || e.usageLimitLanded()
}

var (
	_ SessionSignalParser = (*sessionFakeEngine)(nil)
	_ SessionProber       = (*sessionFakeEngine)(nil)
	_ ActivityReader      = (*sessionFakeEngine)(nil)
	_ TurnProgressReader  = (*sessionFakeEngine)(nil)
	_ UsageLimitReader    = (*sessionFakeEngine)(nil)
)

// activityEngine is an engine double that reads transcript activity from a table keyed by the turn end's message.
type activityEngine struct {
	*fakeEngine
	byMessage map[string]TurnEndActivity
}

func (e *activityEngine) TurnEndActivity(turnEnd Event) TurnEndActivity {
	return e.byMessage[turnEnd.Message]
}

// signalActivityEngine is an engine double that reads transcript activity and session signals.
// STOP: and ASK: lines are unstamped Stop and ask records.
// SIG-STOP@<time> is a stamped Stop record.
// SIG-IDLE@<time> is a stamped idle notice, not a record.
// SIG-APIERR:<text> is an API-error turn end carrying <text> as its error, which yields no event.
type signalActivityEngine struct {
	*activityEngine
}

func (e signalActivityEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	var signals []SessionSignal
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case strings.HasPrefix(line, "SIG-APIERR:"):
			signals = append(signals, SessionSignal{Kind: SessionSignalAPIErrorTurnEnd, ErrorText: strings.TrimPrefix(line, "SIG-APIERR:"), Raw: []byte(line)})
		case strings.HasPrefix(line, "STOP:"), strings.HasPrefix(line, "ASK:"):
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnEnd, Event: true})
		case strings.HasPrefix(line, "SIG-STOP@"):
			at, _ := time.Parse(time.RFC3339, strings.TrimPrefix(line, "SIG-STOP@"))
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnEnd, At: at, Event: true})
		case strings.HasPrefix(line, "SIG-IDLE@"):
			at, _ := time.Parse(time.RFC3339, strings.TrimPrefix(line, "SIG-IDLE@"))
			signals = append(signals, SessionSignal{Kind: SessionSignalIdleNotice, At: at})
		}
	}
	return signals, len(data)
}

// forkReaderEngine is a fakeEngine with the OutstandingForkReader capability.
// It records the arguments of each read and answers a fixed fork list.
type forkReaderEngine struct {
	fakeEngine

	forks    []BackgroundTask
	sessions []string
	workdirs []string
}

func (e *forkReaderEngine) OutstandingForks(sessionID, workdir string) ([]BackgroundTask, error) {
	e.sessions = append(e.sessions, sessionID)
	e.workdirs = append(e.workdirs, workdir)
	return e.forks, nil
}

// readEngine is a fakeEngine that parses session signals from lines of the form <kind>@<time>.
// The kinds are START, END, SESSION, ASK and ASKEND, and a line may end in |<session id>.
// It answers liveness, the interrupt marker and the transcript API-error marker from its fields.
type readEngine struct {
	*fakeEngine
	// livenessByID answers ProcessLiveness; an id it does not name reads alive.
	livenessByID map[string]Liveness
	interruptAt  time.Time
	apiError     bool
}

func (e *readEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	var signals []SessionSignal
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		body, sessionID, _ := strings.Cut(line, "|")
		kind, stamp, _ := strings.Cut(body, "@")
		at, _ := time.Parse(time.RFC3339, stamp)
		signal := SessionSignal{At: at, SessionID: sessionID, Raw: []byte(line)}
		switch kind {
		case "START":
			signal.Kind = SessionSignalTurnStart
		case "END":
			signal.Kind = SessionSignalTurnEnd
		case "SESSION":
			signal.Kind = SessionSignalSessionStart
		case "ASK":
			signal.Kind = SessionSignalAsk
		case "ASKEND":
			signal.Kind = SessionSignalAskEnd
		}
		signals = append(signals, signal)
	}
	return signals, len(data)
}

func (e *readEngine) ProcessLiveness(sessionID string) Liveness {
	if liveness, ok := e.livenessByID[sessionID]; ok {
		return liveness
	}
	return LivenessAlive
}

func (e *readEngine) TurnStartInterrupt(SessionSignal) (time.Time, bool) {
	return e.interruptAt, !e.interruptAt.IsZero()
}

func (e *readEngine) TurnEndActivity(Event) TurnEndActivity {
	return TurnEndActivity{APIError: e.apiError, APIErrorText: "API Error: 529"}
}

// usageEngine is a fake engine that also implements UsageReader with a scripted reading and records its calls.
// It reads events lines the way readEngine does.
type usageEngine struct {
	fakeEngine
	reading SessionUsage
	calls   []sessionsReadCall
}

func (e *usageEngine) SessionUsage(sessionIDs []string, workdir string) SessionUsage {
	e.calls = append(e.calls, sessionsReadCall{sessionIDs, workdir})
	return e.reading
}

func (e *usageEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	return (&readEngine{}).ParseSessionSignals(data)
}

// waitingEngine is a fakeEngine whose ParseEvents also maps a "WAIT:<message>" line to an EventWaiting.
type waitingEngine struct {
	fakeEngine
	// outstanding is attached to every EventWaiting the engine parses.
	outstanding []BackgroundTask
}

func (e *waitingEngine) ParseEvents(data []byte) ([]Event, error) {
	var events []Event
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if msg, ok := strings.CutPrefix(trimmed, "WAIT:"); ok {
			events = append(events, Event{Kind: EventWaiting, Message: msg, Raw: []byte(trimmed), Outstanding: e.outstanding})
			continue
		}
		parsed, err := e.fakeEngine.ParseEvents([]byte(line))
		if err != nil {
			return nil, err
		}
		events = append(events, parsed...)
	}
	return events, nil
}

// scriptedReplyProbe is a reply probe whose answer a test changes between ticks.
// It records the strands it was asked about.
type scriptedReplyProbe struct {
	mu      sync.Mutex
	awaits  bool
	err     error
	strands []string
}

// probe records strand and returns the scripted answer and error.
func (p *scriptedReplyProbe) probe(strand string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.strands = append(p.strands, strand)
	return p.awaits, p.err
}

// set changes the scripted answer to awaits.
func (p *scriptedReplyProbe) set(awaits bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.awaits = awaits
}

// asked returns a copy of the strands asked about, in call order.
func (p *scriptedReplyProbe) asked() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.strands)
}

// deathScript scripts the registry's liveness reading and the events file across the ticks of one wait.
// liveness is the reading from the first tick, and steps[i] is applied when the wait sleeps after tick i+1.
type deathScript struct {
	liveness Liveness
	steps    []deathStep
}

// deathStep is one change between two ticks: a new liveness reading, a line appended to the events file, or both.
type deathStep struct {
	liveness   Liveness
	appendLine string
}

// stepsOn returns the clock steps that apply the script's steps to engine and the events file at eventsPath.
func (d *deathScript) stepsOn(t *testing.T, engine *sessionFakeEngine, eventsPath string) []func() {
	var steps []func()
	for _, step := range d.steps {
		steps = append(steps, func() {
			if step.appendLine == "" {
				engine.liveness = step.liveness
				return
			}
			file, err := os.OpenFile(eventsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				t.Errorf("open events: %v", err)
				return
			}
			defer file.Close()
			if _, err := file.WriteString(step.appendLine + "\n"); err != nil {
				t.Errorf("append events: %v", err)
			}
		})
	}
	return steps
}
