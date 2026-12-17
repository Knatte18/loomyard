// fakes_test.go implements the hermetic test doubles that shuttleengine's run-loop tests drive.
// fakeReed is a ReedOps double that records every call and scripts Status and CapturePane per call.
// fakeEngine is an Engine double with canned or scripted launch, startup, interrupt, compose and audit results.
// Neither fake asserts anything itself; tests inspect their recorded calls.

package shuttleengine

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/Knatte18/loomyard/internal/reedengine"
)

// fakeReed is a hermetic ReedOps double that never touches tmux.
// CallLog records every call as a short formatted tag; Status and CapturePane are scripted via FIFO queues.
type fakeReed struct {
	mu sync.Mutex

	CallLog []string // Ordered cross-method call log.

	AddStrandCalls  []reedengine.AddSpec
	AddStrandResult reedengine.Strand
	AddStrandErr    error

	RemoveStrandCalls []struct {
		GUID      string
		Recursive bool
	}
	RemoveStrandErr error
	// RemoveStrandErrQueue is consumed FIFO by RemoveStrand, one per call, before RemoveStrandErr; a nil entry succeeds.
	RemoveStrandErrQueue []error

	// EndStrandProcessErr, ReleaseStrandHoldErr and RelaunchStrandErr fail the matching call after it is recorded.
	EndStrandProcessErr  error
	ReleaseStrandHoldErr error
	RelaunchStrandErr    error
	// OnEndStrandProcess runs after EndStrandProcess records its call and outside the fake's lock,
	// so a test can interleave a stop between the hold and the relaunch.
	OnEndStrandProcess func()
	// RelaunchStrandCalls records every RelaunchStrand call.
	RelaunchStrandCalls []struct {
		GUID string
		Spec reedengine.RelaunchSpec
	}

	StatusQueue []reedengine.StatusResult // Consumed FIFO by Status; last value sticks once drained.
	StatusErr   error

	CaptureQueue []string // Consumed FIFO by CapturePane, like StatusQueue.
	CaptureErr   error
	// CaptureErrQueue is consumed FIFO by CapturePane, last entry sticking like CaptureQueue.
	// A nil entry answers from CaptureQueue, a non-nil entry fails that call, and CaptureErr fails every call.
	CaptureErrQueue []error

	SendTextCalls []struct {
		GUID   string
		Text   string
		Submit bool
	}
	SendTextErr error

	SendKeyCalls []struct{ GUID, Key string }
	SendKeyErr   error
	// SendKeyErrQueue is consumed FIFO by SendKey, last entry sticking like CaptureErrQueue.
	// A non-nil entry fails that call, a nil entry succeeds, and SendKeyErr fails every call while the queue is empty.
	SendKeyErrQueue []error

	// WaitMarkCalls records every SetWaitMark call, kept out of CallLog so exact-sequence tests stay valid.
	WaitMarkCalls []waitMarkCall
	WaitMarkErr   error

	PasteSubmitCalls []struct {
		GUID   string
		Text   string
		Submit bool
	}
	PasteSubmitErr error

	// ActiveQueue is consumed FIFO by OperatorActive, last value sticks, an empty queue reads not active.
	// OperatorActive stays out of CallLog, like SetWaitMark.
	ActiveQueue []bool
	ActivityErr error
	// ActivityErrQueue is consumed FIFO by OperatorActive, last entry sticking like CaptureErrQueue.
	// A non-nil entry fails that call and a nil entry answers from ActiveQueue; ActivityErr keeps failing every call.
	ActivityErrQueue []error
}

// countLevelLines counts the lines of a captured log at level (WARN, INFO or DEBUG) that contain text.
func countLevelLines(log, level, text string) int {
	count := 0
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "level="+level) && strings.Contains(line, text) {
			count++
		}
	}
	return count
}

// requireFailureEpisode requires log to hold exactly one WARN line of failure and exactly one INFO line of recovery.
// It also requires debugLines DEBUG lines of the failure, each stamped with failed_ticks=.
func requireFailureEpisode(t *testing.T, log, failure string, debugLines int, recovery string) {
	t.Helper()
	if got := countLevelLines(log, "WARN", failure); got != 1 {
		t.Errorf("WARN lines of %q = %d, want 1; log: %s", failure, got, log)
	}
	if got := countLevelLines(log, "DEBUG", failure); got != debugLines {
		t.Errorf("DEBUG lines of %q = %d, want %d; log: %s", failure, got, debugLines, log)
	}
	stamped := 0
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "level=DEBUG") && strings.Contains(line, failure) && strings.Contains(line, "failed_ticks=") {
			stamped++
		}
	}
	if stamped != debugLines {
		t.Errorf("DEBUG lines of %q stamped with failed_ticks= = %d, want %d; log: %s", failure, stamped, debugLines, log)
	}
	if got := countLevelLines(log, "INFO", recovery); got != 1 {
		t.Errorf("INFO lines of %q = %d, want 1; log: %s", recovery, got, log)
	}
}

// waitMarkCall is one recorded SetWaitMark call;
// an empty Label is a clear.
type waitMarkCall struct{ GUID, Label string }

func (m *fakeReed) AddStrand(spec reedengine.AddSpec) (reedengine.Strand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, "AddStrand")
	m.AddStrandCalls = append(m.AddStrandCalls, spec)
	if m.AddStrandErr != nil {
		return reedengine.Strand{}, m.AddStrandErr
	}
	return m.AddStrandResult, nil
}

func (m *fakeReed) RemoveStrand(guid string, recursive bool) (reedengine.Removed, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, "RemoveStrand")
	m.RemoveStrandCalls = append(m.RemoveStrandCalls, struct {
		GUID      string
		Recursive bool
	}{guid, recursive})
	if len(m.RemoveStrandErrQueue) > 0 {
		err := m.RemoveStrandErrQueue[0]
		m.RemoveStrandErrQueue = m.RemoveStrandErrQueue[1:]
		return reedengine.Removed{}, err
	}
	if m.RemoveStrandErr != nil {
		return reedengine.Removed{}, m.RemoveStrandErr
	}
	return reedengine.Removed{}, nil
}

func (m *fakeReed) EndStrandProcess(guid string) error {
	m.mu.Lock()
	m.CallLog = append(m.CallLog, "EndStrandProcess")
	hook := m.OnEndStrandProcess
	err := m.EndStrandProcessErr
	m.mu.Unlock()
	if hook != nil {
		hook()
	}
	return err
}

func (m *fakeReed) ReleaseStrandHold(guid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, "ReleaseStrandHold")
	return m.ReleaseStrandHoldErr
}

func (m *fakeReed) RelaunchStrand(guid string, spec reedengine.RelaunchSpec) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, "RelaunchStrand")
	m.RelaunchStrandCalls = append(m.RelaunchStrandCalls, struct {
		GUID string
		Spec reedengine.RelaunchSpec
	}{guid, spec})
	return m.RelaunchStrandErr
}

func (m *fakeReed) Status() (reedengine.StatusResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, "Status")
	if m.StatusErr != nil {
		return reedengine.StatusResult{}, m.StatusErr
	}
	if len(m.StatusQueue) == 0 {
		return reedengine.StatusResult{}, nil
	}
	result := m.StatusQueue[0]
	if len(m.StatusQueue) > 1 {
		m.StatusQueue = m.StatusQueue[1:]
	}
	return result, nil
}

func (m *fakeReed) SendText(guid, text string, submit bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, "SendText:"+text)
	m.SendTextCalls = append(m.SendTextCalls, struct {
		GUID   string
		Text   string
		Submit bool
	}{guid, text, submit})
	return m.SendTextErr
}

func (m *fakeReed) SendKey(guid, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, "SendKey:"+key)
	m.SendKeyCalls = append(m.SendKeyCalls, struct{ GUID, Key string }{guid, key})
	if len(m.SendKeyErrQueue) > 0 {
		scripted := m.SendKeyErrQueue[0]
		if len(m.SendKeyErrQueue) > 1 {
			m.SendKeyErrQueue = m.SendKeyErrQueue[1:]
		}
		return scripted
	}
	return m.SendKeyErr
}

func (m *fakeReed) PasteSubmit(guid, text string, submit bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, fmt.Sprintf("paste:%s:%s:%t", guid, text, submit))
	m.PasteSubmitCalls = append(m.PasteSubmitCalls, struct {
		GUID   string
		Text   string
		Submit bool
	}{guid, text, submit})
	return m.PasteSubmitErr
}

func (m *fakeReed) OperatorActive(string) (bool, time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	const quiet = 5 * time.Second
	if m.ActivityErr != nil {
		return false, quiet, m.ActivityErr
	}
	if len(m.ActivityErrQueue) > 0 {
		scripted := m.ActivityErrQueue[0]
		if len(m.ActivityErrQueue) > 1 {
			m.ActivityErrQueue = m.ActivityErrQueue[1:]
		}
		if scripted != nil {
			return false, quiet, scripted
		}
	}
	if len(m.ActiveQueue) == 0 {
		return false, quiet, nil
	}
	active := m.ActiveQueue[0]
	if len(m.ActiveQueue) > 1 {
		m.ActiveQueue = m.ActiveQueue[1:]
	}
	return active, quiet, nil
}

func (m *fakeReed) SetWaitMark(guid, label string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.WaitMarkCalls = append(m.WaitMarkCalls, waitMarkCall{guid, label})
	return m.WaitMarkErr
}

func (m *fakeReed) CapturePane(guid string) (string, error) {
	return m.capture("CapturePane")
}

// CapturePaneStyled answers from the same capture queues, logging its own name.
func (m *fakeReed) CapturePaneStyled(guid string) (string, error) {
	return m.capture("CapturePaneStyled")
}

func (m *fakeReed) capture(logTag string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, logTag)
	if m.CaptureErr != nil {
		return "", m.CaptureErr
	}
	if len(m.CaptureErrQueue) > 0 {
		scripted := m.CaptureErrQueue[0]
		if len(m.CaptureErrQueue) > 1 {
			m.CaptureErrQueue = m.CaptureErrQueue[1:]
		}
		if scripted != nil {
			return "", scripted
		}
	}
	if len(m.CaptureQueue) == 0 {
		return "", nil
	}
	result := m.CaptureQueue[0]
	if len(m.CaptureQueue) > 1 {
		m.CaptureQueue = m.CaptureQueue[1:]
	}
	return result, nil
}

// fakeReed is checked at compile time against ReedOps.
var _ ReedOps = (*fakeReed)(nil)

// fakeEngine is a hermetic Engine double.
// Prepare returns a canned Launch and writes no files,
// so a test that needs the poll loop to see events seeds events.jsonl itself.
// ParseEvents reads a newline-delimited fixture.
// A line "STOP:<message>" becomes an EventStop with Message set to <message>.
// A line "ASK:<question>" becomes an EventAsk with Message set to <question>.
// Any other line (blank, or missing either prefix) is skipped.
// A real engine's parser must be lenient about partial appends.
// as a real engine's parser must be lenient about partial appends.
// Startup replays StartupScript in FIFO order, and the last entry stays once the script drains.
// An empty script always reports StartupPending.
// InterruptSequence and ComposeSend return fixed choreographies, not scripted ones.
// It implements InterruptGuard: a capture shows a running turn when it contains "RUNNING",
// and the interrupt settle is Settle.
type fakeEngine struct {
	mu sync.Mutex

	// Settle is the interrupt settle delay the fake reports.
	Settle time.Duration

	PrepareLaunch Launch
	PrepareErr    error
	// PrepareHook, when set, runs inside Prepare with the run directory before it returns.
	// A test uses it to plant on-disk state.
	// For example, a run.json directory makes the later run-state save fail.
	// That spares the test a bespoke Engine double.
	PrepareHook  func(runDir string)
	PrepareCalls []struct {
		RunDir string
		Spec   Spec
		Cfg    Config
	}

	// ParseEventsErr, when set, makes every ParseEvents call fail.
	// ParseEventsFailCount, when > 0, makes only the first N calls fail:
	// with ParseEventsErr, or with a generic fixed error when ParseEventsErr is nil.
	// After those calls, ParseEvents succeeds on the same bytes.
	// It proves the poll loop re-reads and re-parses unconsumed bytes after a transient parse failure.
	// The poll loop must keep those bytes, not discard them.
	ParseEventsErr       error
	ParseEventsFailCount int
	parseEventsCallsSeen int

	// trustDismissCaptures records every capture TrustDismissSequence was handed, in call order.
	// mu guards it, because the wait loop calls TrustDismissSequence from its own goroutine.
	trustDismissCaptures []string

	StartupScript []StartupState
	StartupCalls  []string

	// AuditForksResult is returned by AuditForks whenever AuditForksErr is nil.
	// AuditForksCalls records every (sessionID, workdir) pair AuditForks was called with.
	// A test uses it to assert whether AuditForks was called.
	AuditForksResult ForkAudit
	AuditForksErr    error
	AuditForksCalls  []struct {
		SessionID string
		Workdir   string
	}
}

func (e *fakeEngine) Prepare(runDir string, spec Spec, cfg Config) (Launch, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.PrepareCalls = append(e.PrepareCalls, struct {
		RunDir string
		Spec   Spec
		Cfg    Config
	}{runDir, spec, cfg})
	if e.PrepareErr != nil {
		return Launch{}, e.PrepareErr
	}
	if e.PrepareHook != nil {
		e.PrepareHook(runDir)
	}
	return e.PrepareLaunch, nil
}

func (e *fakeEngine) ParseEvents(data []byte) ([]Event, error) {
	e.mu.Lock()
	e.parseEventsCallsSeen++
	callNum := e.parseEventsCallsSeen
	e.mu.Unlock()

	if e.ParseEventsFailCount > 0 && callNum <= e.ParseEventsFailCount {
		if e.ParseEventsErr != nil {
			return nil, e.ParseEventsErr
		}
		return nil, fmt.Errorf("fakeEngine: scripted ParseEvents failure %d/%d", callNum, e.ParseEventsFailCount)
	}
	if e.ParseEventsErr != nil {
		return nil, e.ParseEventsErr
	}

	var events []Event
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if msg, ok := strings.CutPrefix(trimmed, "STOP:"); ok {
			events = append(events, Event{Kind: EventStop, Message: msg, Raw: []byte(trimmed)})
			continue
		}
		if msg, ok := strings.CutPrefix(trimmed, "ASK:"); ok {
			events = append(events, Event{Kind: EventAsk, Message: msg, Raw: []byte(trimmed)})
			continue
		}
	}
	return events, nil
}

func (e *fakeEngine) Startup(capture string) StartupState {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.StartupCalls = append(e.StartupCalls, capture)
	if len(e.StartupScript) == 0 {
		return StartupPending
	}
	next := e.StartupScript[0]
	if len(e.StartupScript) > 1 {
		e.StartupScript = e.StartupScript[1:]
	}
	return next
}

// fakeSetupWayForward is the step the fake names for its setup screen.
const fakeSetupWayForward = "finish the fake provider's setup"

// SetupWayForward names fakeSetupWayForward, so a test finds the engine's step in a setup screen's error.
func (e *fakeEngine) SetupWayForward(string) string { return fakeSetupWayForward }

var _ SetupScreenGuide = (*fakeEngine)(nil)

// InterruptSequence returns the fixed single-Escape interrupt choreography.
// It is not scripted, so a test can assert against it directly.
func (e *fakeEngine) InterruptSequence() []PaneInput {
	return []PaneInput{{Key: "Escape"}}
}

func (e *fakeEngine) RunningTurn(capture string) bool { return strings.Contains(capture, "RUNNING") }

func (e *fakeEngine) InterruptSettle() time.Duration { return e.Settle }

var _ InterruptGuard = (*fakeEngine)(nil)

// TrustDismissSequence records the capture it was handed and returns the fixed single-Enter trust dismissal.
// The recording lets a wait-loop test prove the caller passes the capture Startup classified, not a stale or empty one.
func (e *fakeEngine) TrustDismissSequence(capture string) []PaneInput {
	e.mu.Lock()
	e.trustDismissCaptures = append(e.trustDismissCaptures, capture)
	e.mu.Unlock()
	return []PaneInput{{Key: "Enter"}}
}

// TrustDismissCaptures returns a copy of every capture handed to TrustDismissSequence, in call order.
func (e *fakeEngine) TrustDismissCaptures() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.trustDismissCaptures...)
}

// ComposeSend returns the fixed Escape-then-submit-text choreography.
// It is not scripted, so a test can assert against it directly.
func (e *fakeEngine) ComposeSend(text string) []PaneInput {
	return []PaneInput{
		{Key: "Escape"},
		{Text: text, Submit: true},
	}
}

// PromptCacheLifetime answers zero and no error, so no test-built gate keeps a session warm.
func (e *fakeEngine) PromptCacheLifetime(spec Spec, cfg Config) (time.Duration, error) {
	return 0, nil
}

// KeepWarmCaps answers zero caps and no error, so no test-built gate or wait keeps a session warm.
func (e *fakeEngine) KeepWarmCaps(role string) (time.Duration, time.Duration, error) {
	return 0, 0, nil
}

// AuditForks records the (sessionID, workdir) it was called with and returns the canned result and error.
// A test scripts the audit that a fork-mode done classification attaches to Result.ForkAudit.
// It forwards to AuditForksIncremental with a nil seenTranscripts map.
func (e *fakeEngine) AuditForks(sessionID, workdir string) (ForkAudit, error) {
	return e.AuditForksIncremental(sessionID, workdir, nil)
}

// AuditForksIncremental records the (sessionID, workdir, seenTranscripts) it was called with.
// It returns AuditForksResult and AuditForksErr, minus the reports whose TranscriptPath is a key of seenTranscripts.
// A nil seenTranscripts drops nothing, so a test can assert the seen-set was applied.
func (e *fakeEngine) AuditForksIncremental(sessionID, workdir string, seenTranscripts map[string]bool) (ForkAudit, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.AuditForksCalls = append(e.AuditForksCalls, struct {
		SessionID string
		Workdir   string
	}{sessionID, workdir})
	if e.AuditForksErr != nil {
		return ForkAudit{}, e.AuditForksErr
	}

	result := e.AuditForksResult
	if seenTranscripts == nil {
		return result, nil
	}
	filtered := make([]ForkReport, 0, len(result.Forks))
	for _, report := range result.Forks {
		if seenTranscripts[report.TranscriptPath] {
			continue
		}
		filtered = append(filtered, report)
	}
	result.Forks = filtered
	return result, nil
}

// fakeEngine is checked at compile time against Engine.
var _ Engine = (*fakeEngine)(nil)

// resumeFakeEngine is a fakeEngine with the opt-in SessionResumer and TranscriptCarrier capabilities.
// A test that resumes a session wraps its fake in it, so the plain fake keeps satisfying Engine alone.
// CheckResume records its (sessionID, workdir) and appends "CheckResume" to Order.
// It returns the canned Warning and Err.
// CarryTranscript records its (sessionID, workdir) and appends "CarryTranscript" to Order.
// It returns the canned Copied and CarryErr.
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

func (e *resumeFakeEngine) CarryTranscript(sessionID, workdir, runDir string, _ bool) (bool, error) {
	e.Order = append(e.Order, "CarryTranscript")
	e.CarryCalls = append(e.CarryCalls, struct {
		SessionID string
		Workdir   string
	}{sessionID, workdir})
	return e.Copied, e.CarryErr
}

func (e *resumeFakeEngine) CheckResume(sessionID, workdir, runDir string, _ bool) (string, error) {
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

// resumeFakeEngine is checked at compile time against SessionResumer and TranscriptCarrier.
var (
	_ SessionResumer    = (*resumeFakeEngine)(nil)
	_ TranscriptCarrier = (*resumeFakeEngine)(nil)
)

// readyStart scripts reed and engine so a Start through the pair resolves its startup step ready on the first probe.
// reed's StatusQueue reports reed.AddStrandResult.GUID live with a non-empty PaneID.
// It does so only when StatusQueue is empty, so a test's own liveness answers are kept.
// engine's StartupScript reports StartupReady, but only when StartupScript is empty, for the same reason.
// A gated start probes the pane before it returns a handle.
// Against the empty fakes that probe fails (errStrandNotTracked) or waits out the startup window,
// even though a non-blocking Start reads neither value.
func readyStart(reed *fakeReed, engine *fakeEngine) {
	if len(reed.StatusQueue) == 0 {
		reed.StatusQueue = []reedengine.StatusResult{liveStatus(reed.AddStrandResult.GUID, "%1")}
	}
	if len(engine.StartupScript) == 0 {
		engine.StartupScript = []StartupState{StartupReady}
	}
}

// skillFakeEngine is a fakeEngine with the opt-in SkillLoader capability.
// SkillLoadMessage types "LOAD:<a,b>" for a list,
// and ClassifySkillLoad answers each load turn's report from Reports in order; the last sticks once drained.
type skillFakeEngine struct {
	*fakeEngine

	Timeout time.Duration
	Reports []SkillLoadReport
	// HookState runs the start over a hookStateSkillEngine, with a SessionStart(startup) event already in the events file.
	HookState bool
	// APIErrorLine is the turn end line that the transcript marks as an API error.
	APIErrorLine string
	// Interrupted makes the engine read every turn start as interrupted by the operator.
	Interrupted bool
	// OnClassify, when set, runs after ClassifySkillLoad picked its report, once the load turn's end has been read.
	OnClassify func()

	mu         sync.Mutex
	classified int
}

func (e *skillFakeEngine) SkillLoadMessage(skills []string) string {
	return "LOAD:" + strings.Join(skills, ",")
}

// Prepare delegates to the embedded fake and, for a spec with skills, puts the load message on the launch line.
func (e *skillFakeEngine) Prepare(runDir string, spec Spec, cfg Config) (Launch, error) {
	launch, err := e.fakeEngine.Prepare(runDir, spec, cfg)
	if err != nil {
		return launch, err
	}
	if len(spec.Skills) > 0 {
		launch.Cmd = e.SkillLoadMessage(spec.Skills)
	}
	return launch, nil
}

func (e *skillFakeEngine) ClassifySkillLoad(_ Event, _ []string) SkillLoadReport {
	e.mu.Lock()
	defer e.mu.Unlock()
	var report SkillLoadReport
	if len(e.Reports) > 0 {
		report = e.Reports[min(e.classified, len(e.Reports)-1)]
		e.classified++
	}
	if e.OnClassify != nil {
		e.OnClassify()
	}
	return report
}

func (e *skillFakeEngine) DefaultSkillLoadTimeout() time.Duration { return e.Timeout }

var _ SkillLoader = (*skillFakeEngine)(nil)

// hookStateSkillEngine is a skillFakeEngine that also reads hook state:
// the session signal parser, a live prober, and the idle reading of a session cycler.
// A capture is idle when it starts with "IDLE".
// A pane the test leaves busy is one the pane fallback refuses throughout.
// Every send of the start goes through on the hook fold's reading of the load turn's end.
// That holds both before the prompt offset moves past that end and after it.
type hookStateSkillEngine struct {
	*skillFakeEngine

	hooks idleEngine
}

func (e *hookStateSkillEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	return e.hooks.ParseSessionSignals(data)
}

func (e *hookStateSkillEngine) TurnEndActivity(turnEnd Event) TurnEndActivity {
	return e.hooks.TurnEndActivity(turnEnd)
}

func (e *hookStateSkillEngine) ProcessLiveness(string) Liveness { return LivenessAlive }

func (e *hookStateSkillEngine) TurnStartInterrupt(SessionSignal) (time.Time, bool) {
	return time.Time{}, e.Interrupted
}

func (e *hookStateSkillEngine) ContextTokens(Event) ContextReading { return ContextReading{} }
func (e *hookStateSkillEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	return CompactionBoundary{}, false
}
func (e *hookStateSkillEngine) IdleSession(capture string) bool {
	return e.hooks.IdleSession(capture)
}
func (e *hookStateSkillEngine) PaneTooShort(string) bool                  { return false }
func (e *hookStateSkillEngine) ClearSessionSequence() []PaneInput         { return nil }
func (e *hookStateSkillEngine) ReloadPluginsSequence() []PaneInput        { return nil }
func (e *hookStateSkillEngine) CompactSessionSequence(string) []PaneInput { return nil }

var (
	_ SessionSignalParser = (*hookStateSkillEngine)(nil)
	_ SessionProber       = (*hookStateSkillEngine)(nil)
	_ SessionCycler       = (*hookStateSkillEngine)(nil)
	_ SkillLoader         = (*hookStateSkillEngine)(nil)
	_ ActivityReader      = (*hookStateSkillEngine)(nil)
)

// skillReed is a fakeReed whose pane capture echoes the load message the launch line carried.
// As the pane does, it echoes every text typed into it, so a verified send finds its text.
// It plays a scripted reaction to each "LOAD:<list>" load turn, counting turns from zero:
// a typed one arrives through SendText and the launch-carried first one through AddStrand's Cmd.
// A turn in Hangs never ends.
// One in Dies kills the strand's pane at the second Status call after the turn is played.
// One in LateEnds ends after that many Status calls.
// Any other appends a turn end to the run's events file at once.
type skillReed struct {
	*fakeReed

	EventsPath func() string
	Hangs      map[int]bool
	Dies       map[int]bool
	// LateEnds maps a turn to the number of Status calls before its turn end is appended.
	LateEnds map[int]int
	// TurnEnds maps a turn to the line that ends it in place of a plain turn end, such as an API error's.
	TurnEnds map[int]string
	// OpenTurns makes a hanging or late turn write its turn start at once, as a provider does while it works on the turn.
	OpenTurns bool
	// Carries maps a turn to the turn the operator starts and ends after it, in place of the load the shuttle types again.
	Carries map[int]carriedTurn
	// LoadSendErrs is consumed FIFO by each typed "LOAD:<list>": a non-nil entry fails that send, a nil one types it.
	LoadSendErrs []error
	// Notifier, when set, is the runner's notifier.
	Notifier func(line string) error
	// Screen, when set, is the first line of every capture, ahead of the sent texts.
	Screen string

	loads    int
	ends     int
	dead     bool
	deathIn  int
	lateEnds []lateTurnEnd
	launched []string
}

// lateTurnEnd is a turn end waiting for statusLeft more Status calls before it is appended.
// A raw one is appended as the line stands, with no turn start before it.
type lateTurnEnd struct {
	line       string
	statusLeft int
	raw        bool
}

// carriedTurn is a turn the operator starts after startAfter Status calls and ends after endAfter.
// The count starts once the turn it follows is played, and the startup probe takes the first Status call.
// A startAfter of 2 therefore lands the turn start in the load poll's first call.
type carriedTurn struct {
	startAfter, endAfter int
}

func (r *skillReed) AddStrand(spec reedengine.AddSpec) (reedengine.Strand, error) {
	strand, err := r.fakeReed.AddStrand(spec)
	if err != nil {
		return strand, err
	}
	if list, ok := strings.CutPrefix(spec.Cmd, "LOAD:"); ok {
		r.launched = append(r.launched, spec.Cmd)
		if err := r.playLoad(list); err != nil {
			return reedengine.Strand{}, err
		}
	}
	return strand, nil
}

func (r *skillReed) SendText(guid, text string, submit bool) error {
	if strings.HasPrefix(text, "LOAD:") && len(r.LoadSendErrs) > 0 {
		scripted := r.LoadSendErrs[0]
		r.LoadSendErrs = r.LoadSendErrs[1:]
		if scripted != nil {
			return scripted
		}
	}
	if err := r.fakeReed.SendText(guid, text, submit); err != nil {
		return err
	}
	list, ok := strings.CutPrefix(text, "LOAD:")
	if !ok {
		return nil
	}
	return r.playLoad(list)
}

// playLoad is the reaction to one load turn for list, typed or carried on the launch line.
// A turn in Dies arms the pane's death for the second Status call after it.
// A launch-carried turn thus dies inside the load poll, not in the startup probe's single ready tick.
func (r *skillReed) playLoad(list string) error {
	turn := r.loads
	r.loads++
	if r.Dies[turn] {
		r.deathIn = 2
		return nil
	}
	wait, late := r.LateEnds[turn]
	if r.OpenTurns && (late || r.Hangs[turn]) {
		if err := r.appendEvents("START\n"); err != nil {
			return err
		}
	}
	if r.Hangs[turn] {
		return nil
	}
	line := "STOP:loaded " + list
	if end, scripted := r.TurnEnds[turn]; scripted {
		line = end
	}
	if carried, ok := r.Carries[turn]; ok {
		r.lateEnds = append(r.lateEnds,
			lateTurnEnd{line: "START\n", statusLeft: carried.startAfter, raw: true},
			lateTurnEnd{line: "STOP:carried on\n", statusLeft: carried.endAfter, raw: true},
		)
	}
	if late {
		r.lateEnds = append(r.lateEnds, lateTurnEnd{line: line, statusLeft: wait})
		return nil
	}
	return r.appendTurnEnd(line)
}

func (r *skillReed) appendTurnEnd(line string) error {
	// A real turn's hooks write its start before its end, which the hook fold needs to read the pane idle afterwards.
	if err := r.appendEvents("START\n" + line + "\n"); err != nil {
		return err
	}
	r.ends++
	return nil
}

// appendEvents appends text to the run's events file, creating the file when it is missing.
func (r *skillReed) appendEvents(text string) error {
	f, err := os.OpenFile(r.EventsPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(text)
	return err
}

func (r *skillReed) Status() (reedengine.StatusResult, error) {
	if r.deathIn > 0 {
		r.deathIn--
		r.dead = r.deathIn == 0
	}
	pending := r.lateEnds[:0]
	for _, late := range r.lateEnds {
		late.statusLeft--
		if late.statusLeft > 0 {
			pending = append(pending, late)
			continue
		}
		appendLate := r.appendTurnEnd
		if late.raw {
			appendLate = r.appendEvents
		}
		if err := appendLate(late.line); err != nil {
			return reedengine.StatusResult{}, err
		}
	}
	r.lateEnds = pending
	status, err := r.fakeReed.Status()
	if err != nil || !r.dead {
		return status, err
	}
	strands := append([]reedengine.StrandStatus(nil), status.Strands...)
	for i := range strands {
		strands[i].Live = false
	}
	status.Strands = strands
	return status, nil
}

func (r *skillReed) CapturePane(guid string) (string, error) {
	r.fakeReed.mu.Lock()
	defer r.fakeReed.mu.Unlock()
	var b strings.Builder
	if r.Screen != "" {
		b.WriteString(r.Screen + "\n")
	}
	for _, text := range r.launched {
		b.WriteString(text + "\n")
	}
	for _, call := range r.fakeReed.SendTextCalls {
		b.WriteString(call.Text + "\n")
	}
	return b.String(), nil
}

var _ ReedOps = (*skillReed)(nil)

// sessionFakeEngine is a test engine that parses session signals and answers liveness, interrupts, activity, progress.
// ParseSessionSignals reads "START" as a turn start and "START:<text>" as one carrying <text> as its instruction.
// "APIERR" and "APIERR:<text>" are API-error turn ends, the second carrying <text> as its error.
// "REJECT:<text>" is such a turn end marked ModelRejected, and "AUTHERR:<text>" one marked AuthFailed.
// "STOP:<message>" is a turn end, and "WAIT:<message>" is a turn end carrying outstanding.
// "ASK" is an ask, and "SESSIONSTART" or "SESSIONSTART:<source>" is a session start with that source.
// "SESSIONEND:<reason>" is a session end that ends the process unless its reason is "clear".
// Every signal names session-1, and the read consumes through the last complete line.
// ProcessLiveness answers liveness for any session id.
// TurnStartInterrupt answers interrupted and interruptAt for any turn start.
// TurnEndActivity marks a turn end as an API error when its line is apiErrorLine.
// TurnEndUsageLimited reads a turn end as usage-limited when its line is usageLimitLine.
// With usageLimitLanded set, such a line reads as limited only once it reports true.
// TurnStartProgress answers progress for any turn start.
// With markEvents set, ParseSessionSignals also reads "@<RFC 3339 time>" as the stamp of the next line.
// It sets Event, with that time, on "STOP:", "WAIT:" and "ASK:<message>" lines the event parser yields events from.
// It also sets it on "MARK", a turn end the event parser yields no event from.
// A read then stops before a trailing run of stamp lines with no payload after them.
type sessionFakeEngine struct {
	waitingEngine

	liveness       Liveness
	interrupted    bool
	interruptAt    time.Time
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
		case strings.HasPrefix(trimmed, "AUTHERR:"):
			signal.Kind = SessionSignalAPIErrorTurnEnd
			signal.ErrorText = strings.TrimPrefix(trimmed, "AUTHERR:")
			signal.AuthFailed = true
		case trimmed == "ASK":
			signal.Kind = SessionSignalAsk
		case strings.HasPrefix(trimmed, "EDIT:"):
			// EDIT:<agent id>:<file path>:<content hash>.
			// The agent id is empty for the session's own edit.
			// The content hash is empty for an edit whose file the hook could not read.
			signal.Kind = SessionSignalFileEdit
			var rest string
			signal.AgentID, rest, _ = strings.Cut(strings.TrimPrefix(trimmed, "EDIT:"), ":")
			signal.FilePath, signal.ContentHash, _ = strings.Cut(rest, ":")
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
	return e.interruptAt, e.interrupted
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

// openerFakeEngine is a test engine with the SessionOpener capability.
// OpenLaunch records the directory and the spec it was given and returns the scripted launch or error.
type openerFakeEngine struct {
	fakeEngine

	launch    Launch
	openErr   error
	openDirs  []string
	openSpecs []OpenSpec
}

func (e *openerFakeEngine) OpenLaunch(dir string, spec OpenSpec, cfg Config) (Launch, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.openDirs = append(e.openDirs, dir)
	e.openSpecs = append(e.openSpecs, spec)
	return e.launch, e.openErr
}

var _ SessionOpener = (*openerFakeEngine)(nil)

// idleEngine is a test engine whose SessionCycler reads a capture as idle when it starts with "IDLE".
// Only IdleSession is scripted; the other SessionCycler methods answer empty.
// A test sets StartupScript to StartupReady for the pane to classify ready.
type idleEngine struct {
	sessionFakeEngine
}

func (e *idleEngine) ContextTokens(Event) ContextReading { return ContextReading{} }
func (e *idleEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	return CompactionBoundary{}, false
}
func (e *idleEngine) IdleSession(capture string) bool           { return strings.HasPrefix(capture, "IDLE") }
func (e *idleEngine) PaneTooShort(string) bool                  { return false }
func (e *idleEngine) ClearSessionSequence() []PaneInput         { return nil }
func (e *idleEngine) ReloadPluginsSequence() []PaneInput        { return nil }
func (e *idleEngine) CompactSessionSequence(string) []PaneInput { return nil }

var _ SessionCycler = (*idleEngine)(nil)

// readinessEngine is a test engine with the InputBoxReader capability and a scripted PaneTooShort.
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

func (e *readinessEngine) SubmitSettle() time.Duration { return 0 }

func (e *readinessEngine) TypeSequence(text string) []PaneInput { return []PaneInput{{Text: text}} }

var (
	_ SessionCycler  = (*readinessEngine)(nil)
	_ InputBoxReader = (*readinessEngine)(nil)
)

// pickerEngine is a test engine with the RewindPickerReader capability:
// a capture shows the picker when it contains "REWIND-PICKER".
type pickerEngine struct {
	readinessEngine
}

func (e *pickerEngine) RewindPicker(capture string) bool {
	return strings.Contains(capture, "REWIND-PICKER")
}

// pickerOnlyEngine is a test engine that reads the picker without being a SessionCycler.
// A capture shows the picker when it contains "REWIND-PICKER".
type pickerOnlyEngine struct {
	fakeEngine
}

func (e *pickerOnlyEngine) RewindPicker(capture string) bool {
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
	_ RewindPickerReader      = (*pickerOnlyEngine)(nil)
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

// idleReed is a fakeReed whose pane reads busyFrame until idleAt on its clock.
// After that it reads "IDLE" followed by the last text typed.
// A zero idleAt reads idle at once, and a zero failAt never fails a capture.
// From failAt on, every capture fails.
type idleReed struct {
	*fakeReed

	clock     Clock
	idleAt    time.Time
	busyFrame string
	failAt    time.Time
	// typedAt is the clock time of the first SendText; zero while nothing was typed.
	typedAt time.Time
}

func (r *idleReed) SendText(guid, text string, submit bool) error {
	if r.typedAt.IsZero() {
		r.typedAt = r.clock.Now()
	}
	return r.fakeReed.SendText(guid, text, submit)
}

func (r *idleReed) CapturePane(guid string) (string, error) {
	r.fakeReed.mu.Lock()
	r.CallLog = append(r.CallLog, "CapturePane")
	typed := ""
	if n := len(r.SendTextCalls); n > 0 {
		typed = r.SendTextCalls[n-1].Text
	}
	r.fakeReed.mu.Unlock()

	now := r.clock.Now()
	if !r.failAt.IsZero() && !now.Before(r.failAt) {
		return "", fmt.Errorf("pane gone")
	}
	if now.Before(r.idleAt) {
		return r.busyFrame, nil
	}
	return "IDLE\n" + typed, nil
}

var _ ReedOps = (*idleReed)(nil)

// tuiReed is a fakeReed standing in for a Claude pane over time on its clock.
// The pane reads "IDLE", then the history of submitted texts and the input box after a caret.
// An operator is active in it until activeUntil.
// While working is set the pane reads a turn in flight in place of "IDLE".
// Typed text lands in the box, and C-u empties it.
// Enter submits the box into the history once swallowEnterUntil has passed.
// While picker is set the pane shows it alone, and Escape clears it unless pickerSticky is set.
type tuiReed struct {
	*fakeReed

	clock             Clock
	activeUntil       time.Time
	swallowEnterUntil time.Time
	working           bool

	picker       string
	pickerSticky bool

	box     string
	history []string
	// typedAt is the clock time of the first SendText; zero while nothing was typed.
	typedAt time.Time
	// clears counts the C-u keys played.
	clears int
	// keepOnClear makes C-u leave the box as it is, as when a character survives the clear.
	keepOnClear bool
	// suggestion is the prompt suggestion drawn after the caret while the box is empty; empty draws nothing.
	suggestion string
}

func (r *tuiReed) SendText(guid, text string, submit bool) error {
	if r.typedAt.IsZero() {
		r.typedAt = r.clock.Now()
	}
	r.box += text
	if submit {
		r.submitBox()
	}
	return r.fakeReed.SendText(guid, text, submit)
}

// PasteSubmit puts text into the box as one paste and submits it unless the Enter is swallowed.
// A text of pasteCollapseRunes or more characters collapses into the placeholder, as Claude Code does.
func (r *tuiReed) PasteSubmit(guid, text string, submit bool) error {
	if r.typedAt.IsZero() {
		r.typedAt = r.clock.Now()
	}
	if len([]rune(text)) >= pasteCollapseRunes {
		r.box += pastePlaceholder
	} else {
		r.box += text
	}
	if submit && !r.clock.Now().Before(r.swallowEnterUntil) {
		r.submitBox()
	}
	return r.fakeReed.PasteSubmit(guid, text, submit)
}

func (r *tuiReed) SendKey(guid, key string) error {
	switch key {
	case "C-u":
		if !r.keepOnClear {
			r.box = ""
		}
		r.clears++
	case "Enter":
		if !r.clock.Now().Before(r.swallowEnterUntil) {
			r.submitBox()
		}
	case "Escape":
		if !r.pickerSticky {
			r.picker = ""
		}
	}
	return r.fakeReed.SendKey(guid, key)
}

func (r *tuiReed) submitBox() {
	if r.box != "" {
		r.history = append(r.history, r.box)
		r.box = ""
	}
}

func (r *tuiReed) CapturePane(guid string) (string, error) {
	if _, err := r.fakeReed.CapturePane(guid); err != nil {
		return "", err
	}
	return r.frame(r.suggestion), nil
}

// CapturePaneStyled draws the pane with the suggestion wrapped in ~ marks, as a styled capture marks placeholder cells.
func (r *tuiReed) CapturePaneStyled(guid string) (string, error) {
	if _, err := r.fakeReed.CapturePaneStyled(guid); err != nil {
		return "", err
	}
	suggestion := r.suggestion
	if suggestion != "" {
		suggestion = "~" + suggestion + "~"
	}
	return r.frame(suggestion), nil
}

// frame draws the pane with drawnSuggestion after the caret while the box is empty.
func (r *tuiReed) frame(drawnSuggestion string) string {
	if r.picker != "" {
		return r.picker
	}
	box := r.box
	if box == "" {
		box = drawnSuggestion
	}
	if r.working {
		return "working (esc to interrupt)\n❯ " + box
	}
	return "IDLE\n" + strings.Join(r.history, "\n") + "\n❯ " + box
}

// OperatorActive reads an operator active in the pane until activeUntil and answers from the embedded fakeReed after.
func (r *tuiReed) OperatorActive(guid string) (bool, time.Duration, error) {
	if r.clock.Now().Before(r.activeUntil) {
		return true, 5 * time.Second, nil
	}
	return r.fakeReed.OperatorActive(guid)
}

// blankMarkedSpans replaces every ~…~ span of a fake capture, tildes included, by spaces.
// The blanks stand in for a provider's placeholder cells.
func blankMarkedSpans(styled string) string {
	var out strings.Builder
	for {
		open := strings.Index(styled, "~")
		if open < 0 {
			break
		}
		closeAt := strings.Index(styled[open+1:], "~")
		if closeAt < 0 {
			break
		}
		span := styled[open : open+1+closeAt+1]
		out.WriteString(styled[:open])
		out.WriteString(strings.Repeat(" ", len([]rune(span))))
		styled = styled[open+len(span):]
	}
	out.WriteString(styled)
	return out.String()
}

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
// The capture has both the input box and the running-turn check that Claude's pane probe uses.
type guardedReadinessEngine struct {
	*readinessEngine
}

func (e *guardedReadinessEngine) RunningTurn(capture string) bool {
	return strings.Contains(capture, "RUNNING")
}

func (e *guardedReadinessEngine) InterruptSettle() time.Duration { return 0 }

var _ InterruptGuard = (*guardedReadinessEngine)(nil)

// restoreReed is a fakeReed whose pane keeps its state across an interrupt, as Claude's does.
// Before the key it draws a running turn and a box;
// after an Escape it draws a box holding the restored prompt that C-u and BSpace then delete.
// Each capture first runs the embedded fakeReed's capture;
// CaptureErrQueue fails a scripted capture, counted over every capture of the call.
// Each key is recorded through the embedded fakeReed, whose SendKeyErrQueue fails a scripted key.
type restoreReed struct {
	*fakeReed
	// before is the box text before the key; empty for an empty box.
	before string
	// idleBefore draws no RUNNING before the key.
	idleBefore bool
	// suggestion is a placeholder drawn in an empty box before the key; plain in CapturePane, ~-marked in CapturePaneStyled.
	suggestion string
	// restored are the box lines drawn after the key.
	restored []string
	// lateRestore draws the restored lines only from the second capture after the key.
	lateRestore bool
	// afterHead is the first line of every frame after the key, IDLE when empty; NOBOX draws no caret line at all.
	afterHead string

	escaped       bool
	capturesAfter int
	rows          []string
}

func (r *restoreReed) CapturePane(guid string) (string, error) {
	if _, err := r.fakeReed.CapturePane(guid); err != nil {
		return "", err
	}
	return r.frame(false), nil
}

func (r *restoreReed) CapturePaneStyled(guid string) (string, error) {
	if _, err := r.fakeReed.CapturePaneStyled(guid); err != nil {
		return "", err
	}
	return r.frame(true), nil
}

func (r *restoreReed) SendKey(guid, key string) error {
	if err := r.fakeReed.SendKey(guid, key); err != nil {
		return err
	}
	switch {
	case key == "Escape":
		r.escaped = true
		r.rows = append([]string(nil), r.restored...)
		if len(r.rows) == 0 {
			r.rows = []string{""}
		}
	case key == "C-u" && r.escaped:
		r.rows[len(r.rows)-1] = ""
	case key == "BSpace" && r.escaped:
		last := len(r.rows) - 1
		switch {
		case r.rows[last] == "" && last > 0:
			r.rows = r.rows[:last]
		case r.rows[last] != "":
			runes := []rune(r.rows[last])
			r.rows[last] = string(runes[:len(runes)-1])
		}
	}
	return nil
}

// frame draws the pane: styled wraps the suggestion in ~ marks, as the styled capture marks its placeholder cells.
func (r *restoreReed) frame(styled bool) string {
	if !r.escaped {
		head := "RUNNING"
		if r.idleBefore {
			head = "IDLE"
		}
		box := r.before
		if box == "" && r.suggestion != "" {
			box = r.suggestion
			if styled {
				box = "~" + box + "~"
			}
		}
		return head + "\n❯ " + box
	}
	r.capturesAfter++
	head := r.afterHead
	if head == "" {
		head = "IDLE"
	}
	if head == "NOBOX" {
		return head
	}
	rows := r.rows
	if r.lateRestore && r.capturesAfter == 1 {
		rows = []string{""}
	}
	lines := []string{head}
	for index, row := range rows {
		if index == 0 {
			lines = append(lines, "❯ "+row)
		} else {
			lines = append(lines, "  "+row)
		}
	}
	return strings.Join(lines, "\n")
}

// boxText is the text the box holds now, its non-empty rows joined by a space.
func (r *restoreReed) boxText() string {
	var texts []string
	for _, row := range r.rows {
		if row != "" {
			texts = append(texts, row)
		}
	}
	return strings.Join(texts, " ")
}

// restoreEngine is a fake engine for a pane that draws RUNNING as a running turn, with a 2 s settle.
// Its Startup reads ready unless the capture holds SHELL, and it clears a restored prompt as Claude does.
type restoreEngine struct {
	*fakeEngine
	// singleClear makes RestoredPromptClearSequence answer one bare C-u whatever the box holds.
	singleClear bool
}

func newRestoreEngine() *restoreEngine {
	return &restoreEngine{fakeEngine: &fakeEngine{Settle: 2 * time.Second}}
}

func (e *restoreEngine) Startup(capture string) StartupState {
	if strings.Contains(capture, "SHELL") {
		return StartupPending
	}
	return StartupReady
}

// InputBoxText reads the caret row and the rows after it, joined by a space.
func (e *restoreEngine) InputBoxText(capture string) (string, bool) {
	rows, ok := boxRows(capture)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(strings.Join(rows, " ")), true
}

func (e *restoreEngine) SubmitSettle() time.Duration { return 0 }

func (e *restoreEngine) TypeSequence(text string) []PaneInput {
	return []PaneInput{{Text: text}}
}

// RestoredPromptClearSequence returns one C-u per row from the first to the last row holding text;
// blank rows between them are included, with a BSpace between each pair.
func (e *restoreEngine) RestoredPromptClearSequence(capture string) []PaneInput {
	if e.singleClear {
		return []PaneInput{{Key: "C-u"}}
	}
	rows, ok := boxRows(capture)
	if !ok {
		return nil
	}
	first, last := -1, -1
	for index, row := range rows {
		if row != "" {
			if first < 0 {
				first = index
			}
			last = index
		}
	}
	if first < 0 {
		return nil
	}
	var keys []PaneInput
	for count := 0; count <= last-first; count++ {
		if count > 0 {
			keys = append(keys, PaneInput{Key: "BSpace"})
		}
		keys = append(keys, PaneInput{Key: "C-u"})
	}
	return keys
}

// boxRows returns the trimmed text of the caret row and every row after it;
// ok is false when the capture holds no caret row.
func boxRows(capture string) (rows []string, ok bool) {
	for _, line := range strings.Split(capture, "\n") {
		if !ok {
			if text, found := strings.CutPrefix(line, "❯"); found {
				ok = true
				rows = append(rows, strings.TrimSpace(text))
			}
			continue
		}
		rows = append(rows, strings.TrimSpace(line))
	}
	return rows, ok
}

// styledRestoreEngine is a fake engine that reads a styled capture by blanking its ~…~ spans.
type styledRestoreEngine struct {
	*restoreEngine
}

func (e *styledRestoreEngine) PlainBoxCapture(styled string) string {
	return blankMarkedSpans(styled)
}

var (
	_ InputBoxReader        = (*restoreEngine)(nil)
	_ RestoredPromptClearer = (*restoreEngine)(nil)
	_ StyledBoxReader       = (*styledRestoreEngine)(nil)
)

// styledPasteEngine is a fake engine that reads a styled capture by blanking its ~…~ spans.
type styledPasteEngine struct {
	*strayPasteEngine
}

func (e *styledPasteEngine) PlainBoxCapture(styled string) string {
	return blankMarkedSpans(styled)
}

var (
	_ StyledBoxReader = (*styledReadinessEngine)(nil)
	_ StyledBoxReader = (*styledPasteEngine)(nil)
)

var _ ReedOps = (*tuiReed)(nil)

// tuiEngine is a fake engine that reads its input box from the text after the last caret in a capture.
type tuiEngine struct {
	*clearableBoxEngine
}

func (e *tuiEngine) InputBoxText(capture string) (string, bool) {
	caret := strings.LastIndex(capture, "❯ ")
	if caret < 0 {
		return "", false
	}
	return strings.TrimSpace(capture[caret+len("❯ "):]), true
}

const (
	// pasteCollapseRunes is the rune count from which a fake pane collapses a paste into a placeholder.
	pasteCollapseRunes = 20
	pastePlaceholder   = "[Pasted text #1]"
)

// ownPastePlaceholder reports whether boxText is the placeholder a fake pane makes of a paste of text.
func ownPastePlaceholder(boxText, text string) bool {
	return boxText == pastePlaceholder && len([]rune(text)) >= pasteCollapseRunes
}

// pasteEngine is a fake engine that takes pastes, answering PasteSubmits from pasteSubmits.
type pasteEngine struct {
	*tuiEngine

	pasteSubmits bool
}

func (e *pasteEngine) PasteSubmits() bool { return e.pasteSubmits }

func (e *pasteEngine) OwnPastePlaceholder(boxText, text string) bool {
	return ownPastePlaceholder(boxText, text)
}

// scriptedPasteEngine is a fake engine that takes pastes, with an input box answering what a test scripts.
type scriptedPasteEngine struct {
	*clearableBoxEngine

	pasteSubmits bool
}

func (e *scriptedPasteEngine) PasteSubmits() bool { return e.pasteSubmits }

func (e *scriptedPasteEngine) OwnPastePlaceholder(boxText, text string) bool {
	return ownPastePlaceholder(boxText, text)
}

var (
	_ TextPaster = (*pasteEngine)(nil)
	_ TextPaster = (*scriptedPasteEngine)(nil)
)

// strayPasteEngine is a fake engine that takes pastes and implements StrayInputReader.
// Its idle reading needs an empty box.
// A box holding exactly one character that is neither a letter, a digit nor whitespace is a candidate.
// The hook-derived reading decides once the events file holds a signal, and the pane decides while it holds none.
type strayPasteEngine struct {
	*pasteEngine
}

func (e *strayPasteEngine) IdleSession(capture string) bool {
	text, _ := e.InputBoxText(capture)
	return strings.HasPrefix(capture, "IDLE") && text == ""
}

func (e *strayPasteEngine) StrayInput(capture string) (string, bool) {
	text, _ := e.InputBoxText(capture)
	runes := []rune(text)
	if !strings.HasPrefix(capture, "IDLE") || len(runes) != 1 || unicode.IsLetter(runes[0]) || unicode.IsDigit(runes[0]) || unicode.IsSpace(runes[0]) {
		return "", false
	}
	return text, true
}

var _ StrayInputReader = (*strayPasteEngine)(nil)

// newTUIEngine returns a fake engine whose pane starts ready and whose redraw settle is 100 ms.
func newTUIEngine() *tuiEngine {
	return &tuiEngine{&clearableBoxEngine{inputBoxEngine: &inputBoxEngine{fakeEngine: readyAgentEngine(), settle: 100 * time.Millisecond}}}
}
