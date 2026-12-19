// fakes_test.go implements the hermetic test doubles shuttleengine's tests drive:
// every fake engine, fake reed and pane wrapper.
// fakeReed is a ReedOps double that records every call and scripts Status and CapturePane per call.
// fakeEngine is an Engine double with canned or scripted launch, startup, interrupt, compose and audit results.
// Neither fake asserts anything itself; tests inspect their recorded calls.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	// AddStrandResults is consumed FIFO by AddStrand, one per call, before AddStrandResult.
	AddStrandResults []reedengine.Strand
	// Each of these hooks runs outside the fake's lock.
	// OnAddStrand runs after a successful AddStrand.
	// OnStatus and OnRemoveStrand run at the start of their calls.
	// OnSendKey runs after SendKey records the key it is given.
	OnAddStrand    func()
	OnStatus       func()
	OnRemoveStrand func()
	OnSendKey      func(key string)
	// StatusErrQueue is consumed FIFO by Status, one per call, before StatusErr; a nil entry answers as usual.
	StatusErrQueue []error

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
	strand, err := m.addStrand(spec)
	if err == nil && m.OnAddStrand != nil {
		m.OnAddStrand()
	}
	return strand, err
}

func (m *fakeReed) addStrand(spec reedengine.AddSpec) (reedengine.Strand, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, "AddStrand")
	m.AddStrandCalls = append(m.AddStrandCalls, spec)
	if m.AddStrandErr != nil {
		return reedengine.Strand{}, m.AddStrandErr
	}
	if len(m.AddStrandResults) > 0 {
		strand := m.AddStrandResults[0]
		m.AddStrandResults = m.AddStrandResults[1:]
		return strand, nil
	}
	return m.AddStrandResult, nil
}

func (m *fakeReed) RemoveStrand(guid string, recursive bool) (reedengine.Removed, error) {
	if m.OnRemoveStrand != nil {
		m.OnRemoveStrand()
	}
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
	if m.OnStatus != nil {
		m.OnStatus()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallLog = append(m.CallLog, "Status")
	if len(m.StatusErrQueue) > 0 {
		scripted := m.StatusErrQueue[0]
		m.StatusErrQueue = m.StatusErrQueue[1:]
		if scripted != nil {
			return reedengine.StatusResult{}, scripted
		}
	}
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
	err := m.sendKey(guid, key)
	if m.OnSendKey != nil {
		m.OnSendKey(key)
	}
	return err
}

func (m *fakeReed) sendKey(guid, key string) error {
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
	// ParseEventsFailOn, when non-empty, fails every ParseEvents call whose bytes contain it.
	ParseEventsFailOn string

	// TrustDismissInputs, when non-nil, is what TrustDismissSequence returns in place of the single Enter.
	// An empty one models a gate whose accepting option cannot be located.
	TrustDismissInputs []PaneInput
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
	if e.ParseEventsFailOn != "" && strings.Contains(string(data), e.ParseEventsFailOn) {
		return nil, errors.New("fakeEngine: scripted ParseEvents failure")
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

// TrustDismissSequence records the capture it was handed.
// It returns the trust dismissal, a single Enter unless TrustDismissInputs scripts another.
// The recording lets a wait-loop test prove the caller passes the capture Startup classified, not a stale or empty one.
func (e *fakeEngine) TrustDismissSequence(capture string) []PaneInput {
	e.mu.Lock()
	e.trustDismissCaptures = append(e.trustDismissCaptures, capture)
	e.mu.Unlock()
	if e.TrustDismissInputs != nil {
		return e.TrustDismissInputs
	}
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

// bareEngine offers the Engine methods of the rig engine it embeds and no optional capability.
// A test wraps an engine in it to reach a branch taken when a capability is absent.
type bareEngine struct {
	Engine
}

// auditlessForkEngine meets the forks requirement and offers no other capability, so it has no fork audit.
type auditlessForkEngine struct {
	bareEngine
}

func (auditlessForkEngine) Supports(req Requirement) bool { return req == RequirementForks }

// switchFakeEngine is a hookStateSkillEngine that also resumes sessions and reads the usage limit.
// It also switches accounts and renews logins.
// A turn end whose events line is limitLine reads as the provider's usage limit.
// Prepare records every spec and launch it was given.
// A Prepare of a spec that resumes a session returns that session's id, and a later fresh one returns freshSessionID.
type switchFakeEngine struct {
	*hookStateSkillEngine

	// limitLine is the turn end line the engine reads as the usage limit.
	limitLine string
	// switchAnswers is what SwitchAccount answers, call by call, the last answer sticking; none answers false.
	switchAnswers []bool
	// onSwitch runs inside every SwitchAccount call.
	onSwitch func()
	// prepareFailAt is the Prepare call that fails, counted from one; zero fails none.
	prepareFailAt int
	// freshSessionID is the session id a fresh Prepare returns once the original launches are past.
	freshSessionID string
	// originalLaunches is how many Prepare calls are the run's own launch before any relaunch.
	// It is one for a start and zero for a Wait.
	originalLaunches int
	// checkErr is what CheckResume returns once checkErrAfter calls have succeeded.
	checkErr error
	// checkErrAfter is how many CheckResume calls succeed before checkErr applies; zero applies it to every call.
	checkErrAfter int
	// switchErr is what SwitchAccount fails with once its call is recorded.
	switchErr error
	// carried is what CarryTranscript reports: whether it copied the transcript.
	carried bool
	// renewErr is what RenewLogin fails with once its call is recorded.
	renewErr error
	// onRenew runs inside every RenewLogin call.
	onRenew func()

	mu             sync.Mutex
	checks         int
	prepared       []Spec
	launches       []Launch
	switchRunDirs  []string
	switchTurnEnds []string
	renewals       []renewalCall
}

// newSwitchFakeEngine returns an engine whose first launch is prepareLaunch and whose startup reads ready.
// It reads "STOP:limit" as the usage limit and answers the account switch with true.
func newSwitchFakeEngine(prepareLaunch Launch) *switchFakeEngine {
	inner := &skillFakeEngine{
		fakeEngine: &fakeEngine{PrepareLaunch: prepareLaunch, StartupScript: []StartupState{StartupReady}},
		Timeout:    time.Minute,
		Reports:    []SkillLoadReport{{Verified: true, Loaded: []string{"a"}}},
	}
	return &switchFakeEngine{hookStateSkillEngine: &hookStateSkillEngine{skillFakeEngine: inner}, limitLine: "STOP:limit", switchAnswers: []bool{true}, freshSessionID: "session-fresh"}
}

func (e *switchFakeEngine) Prepare(runDir string, spec Spec, cfg Config) (Launch, error) {
	e.mu.Lock()
	e.prepared = append(e.prepared, spec)
	call := len(e.prepared)
	e.mu.Unlock()
	if call == e.prepareFailAt {
		return Launch{}, errors.New("switchFakeEngine: scripted Prepare failure")
	}
	launch, err := e.skillFakeEngine.Prepare(runDir, spec, cfg)
	if err != nil {
		return Launch{}, err
	}
	launch.ResumeCmd = fmt.Sprintf("resume-%d", call)
	switch {
	case spec.ResumeSessionID != "":
		launch.SessionID = spec.ResumeSessionID
	case call > e.originalLaunches:
		launch.SessionID = e.freshSessionID
	}
	if spec.SkipSkillLoadTurn {
		launch.Cmd, launch.PromptLine = fmt.Sprintf("cmd-%d", call), ""
	}
	e.mu.Lock()
	e.launches = append(e.launches, launch)
	e.mu.Unlock()
	return launch, nil
}

func (e *switchFakeEngine) CarryTranscript(string, string, string, bool) (bool, error) {
	return e.carried, nil
}

func (e *switchFakeEngine) CheckResume(string, string, string, bool) (string, error) {
	e.mu.Lock()
	e.checks++
	call := e.checks
	e.mu.Unlock()
	if call <= e.checkErrAfter {
		return "", nil
	}
	return "", e.checkErr
}

func (e *switchFakeEngine) limited(turnEnd Event) bool {
	return e.limitLine != "" && strings.TrimSpace(string(turnEnd.Raw)) == e.limitLine
}

func (e *switchFakeEngine) TurnEndActivity(turnEnd Event) TurnEndActivity {
	if e.limited(turnEnd) {
		return TurnEndActivity{APIError: true, APIErrorText: "limit", UsageLimit: UsageLimit{Limited: true}}
	}
	return e.hookStateSkillEngine.TurnEndActivity(turnEnd)
}

func (e *switchFakeEngine) TurnEndUsageLimited(turnEnd Event) bool { return e.limited(turnEnd) }

func (e *switchFakeEngine) SwitchAccount(runDir string, turnEnd Event) (bool, error) {
	e.mu.Lock()
	e.switchRunDirs = append(e.switchRunDirs, runDir)
	e.switchTurnEnds = append(e.switchTurnEnds, string(turnEnd.Raw))
	call := len(e.switchRunDirs)
	onSwitch := e.onSwitch
	e.mu.Unlock()
	if onSwitch != nil {
		onSwitch()
	}
	if e.switchErr != nil {
		return false, e.switchErr
	}
	if len(e.switchAnswers) == 0 {
		return false, nil
	}
	return e.switchAnswers[min(call-1, len(e.switchAnswers)-1)], nil
}

func (e *switchFakeEngine) RenewLogin(runDir string, again bool) error {
	e.mu.Lock()
	e.renewals = append(e.renewals, renewalCall{runDir: runDir, again: again})
	onRenew := e.onRenew
	e.mu.Unlock()
	if onRenew != nil {
		onRenew()
	}
	return e.renewErr
}

var (
	_ LoginRenewer        = (*switchFakeEngine)(nil)
	_ AccountSwitcher     = (*switchFakeEngine)(nil)
	_ UsageLimitReader    = (*switchFakeEngine)(nil)
	_ SessionResumer      = (*switchFakeEngine)(nil)
	_ TranscriptCarrier   = (*switchFakeEngine)(nil)
	_ SessionSignalParser = (*switchFakeEngine)(nil)
)

// roomEngine is a fakeEngine that implements LaunchRoomKeeper with scripted answers, the last sticking.
// It records how many strands reed held at each ask, and the time and expected session time of each ask.
type roomEngine struct {
	*fakeEngine

	answers []LaunchRoom
	err     error
	reed    *fakeReed
	clock   Clock
	// strandsAtAsk is the count of AddStrand calls reed had seen at each ask.
	strandsAtAsk  []int
	askedAt       []time.Time
	expectedAtAsk []time.Duration
}

// ReserveLaunchRoom records the ask and answers the next scripted answer.
func (e *roomEngine) ReserveLaunchRoom(_ Spec, expected time.Duration) (LaunchRoom, error) {
	e.strandsAtAsk = append(e.strandsAtAsk, len(e.reed.AddStrandCalls))
	e.askedAt = append(e.askedAt, e.clock.Now())
	e.expectedAtAsk = append(e.expectedAtAsk, expected)
	if e.err != nil {
		return LaunchRoom{}, e.err
	}
	answer := e.answers[min(len(e.strandsAtAsk), len(e.answers))-1]
	return answer, nil
}

// switchAccountEngine is a fakeEngine that implements AccountSwitcher with a scripted answer.
// It records the run directory and turn end each ask carried.
type switchAccountEngine struct {
	*fakeEngine

	relaunch bool
	mu       sync.Mutex
	runDirs  []string
	turnEnds []Event
}

// SwitchAccount records the ask and answers the scripted relaunch.
func (e *switchAccountEngine) SwitchAccount(runDir string, turnEnd Event) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.runDirs = append(e.runDirs, runDir)
	e.turnEnds = append(e.turnEnds, turnEnd)
	return e.relaunch, nil
}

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

// dispatchEngine is a fakeEngine that records every seam method consulted, per instance.
// It answers with values that differ by instance name: its own interrupt key, settle and session commands.
// It carries every optional capability a dispatch row consults.
type dispatchEngine struct {
	*fakeEngine

	name   string
	callMu sync.Mutex
	calls  []string
}

func newDispatchEngine(name string, settle time.Duration) *dispatchEngine {
	return &dispatchEngine{fakeEngine: &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd-" + name}, Settle: settle}, name: name}
}

func (e *dispatchEngine) record(method string) {
	e.callMu.Lock()
	defer e.callMu.Unlock()
	e.calls = append(e.calls, method)
}

func (e *dispatchEngine) consulted() []string {
	e.callMu.Lock()
	defer e.callMu.Unlock()
	return slices.Clone(e.calls)
}

func (e *dispatchEngine) forget() {
	e.callMu.Lock()
	defer e.callMu.Unlock()
	e.calls = nil
}

func (e *dispatchEngine) Prepare(runDir string, spec Spec, cfg Config) (Launch, error) {
	e.record("Prepare")
	return e.fakeEngine.Prepare(runDir, spec, cfg)
}

func (e *dispatchEngine) ParseEvents(data []byte) ([]Event, error) {
	e.record("ParseEvents")
	return e.fakeEngine.ParseEvents(data)
}

func (e *dispatchEngine) Startup(capture string) StartupState {
	e.record("Startup")
	return e.fakeEngine.Startup(capture)
}

func (e *dispatchEngine) InterruptSequence() []PaneInput {
	e.record("InterruptSequence")
	return []PaneInput{{Key: "Interrupt-" + e.name}}
}

func (e *dispatchEngine) RunningTurn(capture string) bool {
	e.record("RunningTurn")
	return e.fakeEngine.RunningTurn(capture)
}

func (e *dispatchEngine) InterruptSettle() time.Duration {
	e.record("InterruptSettle")
	return e.fakeEngine.InterruptSettle()
}

func (e *dispatchEngine) ContextTokens(Event) ContextReading {
	e.record("ContextTokens")
	return ContextReading{Tokens: len(e.name), Known: true}
}

func (e *dispatchEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	e.record("CompactedSince")
	return CompactionBoundary{}, false
}

func (e *dispatchEngine) IdleSession(string) bool {
	e.record("IdleSession")
	return true
}

func (e *dispatchEngine) PaneTooShort(string) bool {
	e.record("PaneTooShort")
	return false
}

func (e *dispatchEngine) ClearSessionSequence() []PaneInput {
	e.record("ClearSessionSequence")
	return []PaneInput{{Text: "/clear-" + e.name, Submit: true}}
}

func (e *dispatchEngine) CompactSessionSequence(focus string) []PaneInput {
	e.record("CompactSessionSequence")
	return []PaneInput{{Text: "/compact-" + e.name + " " + focus, Submit: true}}
}

func (e *dispatchEngine) ReloadPluginsSequence() []PaneInput {
	e.record("ReloadPluginsSequence")
	return []PaneInput{{Text: "/reload-" + e.name, Submit: true}}
}

func (e *dispatchEngine) RemoteControlSequence(name string) []PaneInput {
	e.record("RemoteControlSequence")
	return []PaneInput{{Text: "/remote-control-" + e.name + " " + name, Submit: true}}
}

func (e *dispatchEngine) SkillLoadMessage(skills []string) string {
	e.record("SkillLoadMessage")
	return "LOAD-" + e.name + ":" + strings.Join(skills, ",")
}

func (e *dispatchEngine) ClassifySkillLoad(Event, []string) SkillLoadReport {
	e.record("ClassifySkillLoad")
	return SkillLoadReport{Verified: true}
}

func (e *dispatchEngine) DefaultSkillLoadTimeout() time.Duration {
	e.record("DefaultSkillLoadTimeout")
	return time.Second
}

func (e *dispatchEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	e.record("ParseSessionSignals")
	return nil, len(data)
}

func (e *dispatchEngine) OpenLaunch(string, OpenSpec, Config) (Launch, error) {
	e.record("OpenLaunch")
	return Launch{Cmd: "open-" + e.name, ResumeCmd: "resume-" + e.name, SessionID: "session-" + e.name}, nil
}

var (
	_ SessionCycler       = (*dispatchEngine)(nil)
	_ RemoteController    = (*dispatchEngine)(nil)
	_ SkillLoader         = (*dispatchEngine)(nil)
	_ SessionSignalParser = (*dispatchEngine)(nil)
	_ SessionOpener       = (*dispatchEngine)(nil)
	_ InterruptGuard      = (*dispatchEngine)(nil)
)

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

func (e *resumableFakeEngine) CheckResume(string, string, string, bool) (string, error) {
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

// resumableFakeEngine is checked at compile time against both capabilities the resume needs.
var (
	_ SessionResumer      = (*resumableFakeEngine)(nil)
	_ SessionHolderFinder = (*resumableFakeEngine)(nil)
)

// signalingFakeEngine is a resumableFakeEngine that reads two events lines as session signals.
// SESSION_START is a session start and TURN_START is a turn start.
type signalingFakeEngine struct{ *resumableFakeEngine }

func (e *signalingFakeEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	var signals []SessionSignal
	for _, line := range strings.Split(string(data), "\n") {
		switch strings.TrimSpace(line) {
		case "SESSION_START":
			signals = append(signals, SessionSignal{Kind: SessionSignalSessionStart})
		case "TURN_START":
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnStart})
		}
	}
	return signals, len(data)
}

var _ SessionSignalParser = (*signalingFakeEngine)(nil)

// backgroundWakeEngine is an engine meeting RequirementBackgroundWake and no other requirement.
type backgroundWakeEngine struct{ bareEngine }

func (backgroundWakeEngine) Supports(req Requirement) bool { return req == RequirementBackgroundWake }

// dirCreatingOpenerEngine is an openerFakeEngine whose OpenLaunch creates the session directory.
// It mirrors an engine that writes the session's files.
type dirCreatingOpenerEngine struct{ *openerFakeEngine }

func (e dirCreatingOpenerEngine) OpenLaunch(dir string, spec OpenSpec, cfg Config) (Launch, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Launch{}, err
	}
	return e.openerFakeEngine.OpenLaunch(dir, spec, cfg)
}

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

// supportingEngine is a fakeEngine plus the RequirementSupporter capability over a scripted requirement set.
type supportingEngine struct {
	*fakeEngine

	supported []Requirement
}

func (e supportingEngine) Supports(req Requirement) bool { return slices.Contains(e.supported, req) }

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

// holderFakeEngine is checked at compile time against SessionHolderFinder.
var _ SessionHolderFinder = (*holderFakeEngine)(nil)

// scriptedIdleEngine is a startPasteEngine whose pane reads busy for the first busyReads idle readings and idle after.
// onRead runs before each reading is answered, with the reading's number counted from one.
type scriptedIdleEngine struct {
	*startPasteEngine

	busyReads int
	onRead    func(read int)
	reads     int
}

func (e *scriptedIdleEngine) IdleSession(string) bool {
	e.reads++
	if e.onRead != nil {
		e.onRead(e.reads)
	}
	return e.reads > e.busyReads
}

// inputBoxAnswer is one scripted InputBoxText reading.
type inputBoxAnswer struct {
	text string
	ok   bool
}

// inputBoxEngine wraps a fakeEngine with the InputBoxReader capability over a scripted queue of box answers.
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

func (e *inputBoxEngine) TypeSequence(text string) []PaneInput {
	return []PaneInput{{Key: "Escape"}, {Text: text}}
}

// clearableBoxEngine is an input-box engine with a scripted InputBoxClearer.
// It also has the idle reading, session signals and a session prober.
// A capture is idle when it starts with "IDLE".
// "START" is a turn start and "STOP:<message>" a turn end.
// "SESSIONSTART" or "SESSIONSTART:<source>" is a session start with that source.
// Every turn start reads interrupted when interrupted is set, and TurnStartProgress answers progress for any turn start.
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

func (e *clearableBoxEngine) ContextTokens(Event) ContextReading { return ContextReading{} }
func (e *clearableBoxEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	return CompactionBoundary{}, false
}
func (e *clearableBoxEngine) IdleSession(capture string) bool {
	return strings.HasPrefix(capture, "IDLE")
}
func (e *clearableBoxEngine) PaneTooShort(string) bool { return false }
func (e *clearableBoxEngine) ClearSessionSequence() []PaneInput {
	return nil
}
func (e *clearableBoxEngine) ReloadPluginsSequence() []PaneInput { return nil }
func (e *clearableBoxEngine) CompactSessionSequence(string) []PaneInput {
	return nil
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
	_ SessionCycler       = (*clearableBoxEngine)(nil)
	_ InputBoxClearer     = (*clearableBoxEngine)(nil)
	_ SessionSignalParser = (*clearableBoxEngine)(nil)
	_ TurnProgressReader  = (*clearableBoxEngine)(nil)
)

// cyclerEngine is a fakeEngine that also implements SessionCycler with scripted answers.
type cyclerEngine struct {
	fakeEngine
	idle     bool
	tooShort bool
	clear    []PaneInput
	captures []string
	foci     []string
}

// readyCyclerEngine returns a cyclerEngine whose pane starts ready and reads idle.
func readyCyclerEngine() *cyclerEngine {
	return &cyclerEngine{fakeEngine: fakeEngine{StartupScript: []StartupState{StartupReady}}, idle: true}
}

func (e *cyclerEngine) ContextTokens(Event) ContextReading { return ContextReading{} }
func (e *cyclerEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	return CompactionBoundary{}, false
}
func (e *cyclerEngine) IdleSession(capture string) bool {
	e.captures = append(e.captures, capture)
	return e.idle
}
func (e *cyclerEngine) PaneTooShort(string) bool          { return e.tooShort }
func (e *cyclerEngine) ClearSessionSequence() []PaneInput { return e.clear }
func (e *cyclerEngine) ReloadPluginsSequence() []PaneInput {
	return []PaneInput{{Text: "/reload-plugins", Submit: true}}
}
func (e *cyclerEngine) CompactSessionSequence(focus string) []PaneInput {
	e.foci = append(e.foci, focus)
	return []PaneInput{{Text: "/compact " + focus, Submit: true}}
}

// slashPasteEngine is a paste-path engine whose session commands are one slash-command line each.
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

// clearlessPasteEngine is a paste-path engine with no InputBoxClearer and no SessionSignalParser.
// Of the capabilities of the engine it wraps, it offers TextPaster, InputBoxReader, SessionCycler and RemoteController.
type clearlessPasteEngine struct {
	bareEngine
	rig *slashPasteEngine
}

func (e clearlessPasteEngine) PasteSubmits() bool { return e.rig.PasteSubmits() }
func (e clearlessPasteEngine) OwnPastePlaceholder(boxText, text string) bool {
	return e.rig.OwnPastePlaceholder(boxText, text)
}
func (e clearlessPasteEngine) InputBoxText(capture string) (string, bool) {
	return e.rig.InputBoxText(capture)
}
func (e clearlessPasteEngine) SubmitSettle() time.Duration { return e.rig.SubmitSettle() }
func (e clearlessPasteEngine) TypeSequence(text string) []PaneInput {
	return e.rig.TypeSequence(text)
}
func (e clearlessPasteEngine) ContextTokens(turnEnd Event) ContextReading {
	return e.rig.ContextTokens(turnEnd)
}
func (e clearlessPasteEngine) CompactedSince(turnEnd Event, since time.Time) (CompactionBoundary, bool) {
	return e.rig.CompactedSince(turnEnd, since)
}
func (e clearlessPasteEngine) IdleSession(capture string) bool { return e.rig.IdleSession(capture) }
func (e clearlessPasteEngine) PaneTooShort(capture string) bool {
	return e.rig.PaneTooShort(capture)
}
func (e clearlessPasteEngine) ClearSessionSequence() []PaneInput { return e.rig.ClearSessionSequence() }
func (e clearlessPasteEngine) CompactSessionSequence(focus string) []PaneInput {
	return e.rig.CompactSessionSequence(focus)
}
func (e clearlessPasteEngine) ReloadPluginsSequence() []PaneInput {
	return e.rig.ReloadPluginsSequence()
}
func (e clearlessPasteEngine) RemoteControlSequence(name string) []PaneInput {
	return e.rig.RemoteControlSequence(name)
}

// parserlessPasteEngine is a paste-path engine with no SessionSignalParser:
// it offers the capabilities of the engine it wraps that the paste path reads.
// Those are TextPaster, InputBoxReader, InputBoxClearer, SessionCycler and RemoteController.
type parserlessPasteEngine struct {
	clearlessPasteEngine
}

func (e parserlessPasteEngine) ClearInputSequence() []PaneInput { return e.rig.ClearInputSequence() }

var (
	_ TextPaster       = clearlessPasteEngine{}
	_ InputBoxReader   = clearlessPasteEngine{}
	_ SessionCycler    = clearlessPasteEngine{}
	_ RemoteController = clearlessPasteEngine{}
	_ InputBoxClearer  = parserlessPasteEngine{}
)

// readEngine is a fakeEngine that parses session signals from lines of the form START@<time> or END@<time>.
// Either form may be followed by |<session id>.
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

// startupCheckEngine is a fakeEngine that counts its checks after startup.
type startupCheckEngine struct {
	*fakeEngine
	checks atomic.Int32
}

// CheckAfterStartup counts one check.
func (e *startupCheckEngine) CheckAfterStartup() {
	e.checks.Add(1)
}

// startSendEngine is skillFakeEngine plus the idle reading, an input-box reader and session signals;
// so start's sends can be made busy or unlandable.
// IdleSession answers idle for every capture, InputBoxText answers box and runs onRead first;
// "START" is a turn start.
type startSendEngine struct {
	*skillFakeEngine

	idle bool
	// idleWhen, when set, answers the idle reading in place of idle.
	idleWhen func() bool
	box      string
	onRead   func()
}

func (e *startSendEngine) ContextTokens(Event) ContextReading { return ContextReading{} }
func (e *startSendEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	return CompactionBoundary{}, false
}
func (e *startSendEngine) IdleSession(string) bool {
	if e.idleWhen != nil {
		return e.idleWhen()
	}
	return e.idle
}
func (e *startSendEngine) PaneTooShort(string) bool                  { return false }
func (e *startSendEngine) ClearSessionSequence() []PaneInput         { return nil }
func (e *startSendEngine) ReloadPluginsSequence() []PaneInput        { return nil }
func (e *startSendEngine) CompactSessionSequence(string) []PaneInput { return nil }
func (e *startSendEngine) SubmitSettle() time.Duration               { return 100 * time.Millisecond }
func (e *startSendEngine) TypeSequence(text string) []PaneInput      { return []PaneInput{{Text: text}} }
func (e *startSendEngine) InputBoxText(string) (text string, ok bool) {
	if e.onRead != nil {
		e.onRead()
	}
	return e.box, true
}
func (e *startSendEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	var signals []SessionSignal
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "START" {
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnStart})
		}
	}
	return signals, len(data)
}

var (
	_ SessionCycler       = (*startSendEngine)(nil)
	_ InputBoxReader      = (*startSendEngine)(nil)
	_ SessionSignalParser = (*startSendEngine)(nil)
)

// startPasteEngine is a startSendEngine that takes pastes, whose Enter submits them.
type startPasteEngine struct {
	*startSendEngine
}

func (e *startPasteEngine) PasteSubmits() bool                   { return true }
func (e *startPasteEngine) OwnPastePlaceholder(_, _ string) bool { return false }

// styledStartSendEngine is a startSendEngine whose box reading judges a styled capture, which it takes as plain as it is.
type styledStartSendEngine struct {
	*startSendEngine
}

func (e *styledStartSendEngine) PlainBoxCapture(styled string) string { return styled }

var _ StyledBoxReader = (*styledStartSendEngine)(nil)

// tentAccountsEngine is a fakeEngine with the opt-in TentAccountReader capability.
type tentAccountsEngine struct {
	*fakeEngine
	scriptedTentAccounts
}

// scriptedTentAccounts answers a TentAccountReader's calls from fixed accounts.
// Every start of its engine inside tenter gets ENGINE_QUIET=1.
type scriptedTentAccounts struct {
	// launched maps a record directory's base name to the account its launch ran on; "" answers any other directory.
	// A directory with neither names no account.
	launched map[string]TentAccount
	// launchedErr refuses every launched account.
	launchedErr error
	// next is the account a fresh launch takes.
	next TentAccount
}

func (s scriptedTentAccounts) TentEnv() map[string]string {
	return map[string]string{"ENGINE_QUIET": "1"}
}

func (s scriptedTentAccounts) LaunchedTentAccount(dir string) (TentAccount, bool, error) {
	if s.launchedErr != nil {
		return TentAccount{}, false, s.launchedErr
	}
	if account, found := s.launched[filepath.Base(dir)]; found {
		return account, true, nil
	}
	account, found := s.launched[""]
	return account, found, nil
}

func (s scriptedTentAccounts) NextTentAccount() (TentAccount, error) {
	return s.next, nil
}

// limitWaitEngine is a sessionFakeEngine whose usage-limit line is both an API-error turn end and a Stop event.
// A provider's usage limit is both.
// The limit states the reset resets returns, and none when resets is nil.
// The account switch answers relaunch or switchErr.
// With signalOnly set, the usage-limit line is an API-error turn end alone.
// The event parser then yields no event from it.
type limitWaitEngine struct {
	*sessionFakeEngine

	resets     func() time.Time
	relaunch   bool
	switchErr  error
	signalOnly bool
	// parseFailures is how many reads of the events file fail before one succeeds.
	parseFailures int

	mu   sync.Mutex
	asks int
}

func newLimitWaitEngine(resets func() time.Time) *limitWaitEngine {
	inner := &sessionFakeEngine{
		waitingEngine:  waitingEngine{fakeEngine: fakeEngine{StartupScript: []StartupState{StartupReady}}},
		liveness:       LivenessAlive,
		usageLimitLine: usageLimitLine,
	}
	return &limitWaitEngine{sessionFakeEngine: inner, resets: resets}
}

func (e *limitWaitEngine) ParseEvents(data []byte) ([]Event, error) {
	e.mu.Lock()
	failing := e.parseFailures > 0
	if failing {
		e.parseFailures--
	}
	e.mu.Unlock()
	if failing {
		return nil, errors.New("events file unreadable")
	}
	var events []Event
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == usageLimitLine {
			if !e.signalOnly {
				events = append(events, Event{Kind: EventStop, Message: "usage limit", Raw: []byte(usageLimitLine)})
			}
			continue
		}
		parsed, err := e.sessionFakeEngine.ParseEvents([]byte(line))
		if err != nil {
			return nil, err
		}
		events = append(events, parsed...)
	}
	return events, nil
}

func (e *limitWaitEngine) TurnEndActivity(turnEnd Event) TurnEndActivity {
	if !e.TurnEndUsageLimited(turnEnd) {
		return e.sessionFakeEngine.TurnEndActivity(turnEnd)
	}
	limit := UsageLimit{Limited: true}
	if e.resets != nil {
		limit.ResetsAt = e.resets()
	}
	return TurnEndActivity{APIError: true, APIErrorText: "usage_limit", UsageLimit: limit}
}

func (e *limitWaitEngine) SwitchAccount(string, Event) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asks++
	return e.relaunch, e.switchErr
}

func (e *limitWaitEngine) switchAsks() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.asks
}

var (
	_ AccountSwitcher  = (*limitWaitEngine)(nil)
	_ UsageLimitReader = (*limitWaitEngine)(nil)
	_ ActivityReader   = (*limitWaitEngine)(nil)
)

// limitReadingEngine reads a usage limit as limitWaitEngine does and has no account switch.
type limitReadingEngine struct {
	*limitWaitEngine
}

// SwitchAccount hides limitWaitEngine's switch, so the engine does not satisfy AccountSwitcher.
func (limitReadingEngine) SwitchAccount() {}

// usageEngine is a fake engine that also implements UsageReader with a scripted reading and records its calls.
type usageEngine struct {
	fakeEngine
	reading SessionUsage
	calls   []struct{ SessionID, Workdir string }
}

func (e *usageEngine) SessionUsage(sessionID, workdir string) SessionUsage {
	e.calls = append(e.calls, struct{ SessionID, Workdir string }{sessionID, workdir})
	return e.reading
}

// waitingEngine is a fakeEngine whose ParseEvents also maps a "WAIT:<message>" line to an EventWaiting,
// so the wait loop's handling of that kind is exercised without a provider.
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

// relaunchReed is a skillReed whose one strand, strand-1, is live until EndStrandProcess holds it, and gone once removed.
// RelaunchStrand brings it live again and plays the launch line's load turn, as a relaunched pane would.
// onRelaunch runs after that.
type relaunchReed struct {
	*skillReed

	// endLeavesDead makes a failing EndStrandProcess leave the strand not live, as a process that already exited.
	endLeavesDead bool
	// onRelaunch runs inside every successful RelaunchStrand.
	onRelaunch func()
	// beforeRelaunch runs at the start of every RelaunchStrand, before the fake records the call.
	beforeRelaunch func()

	mu                  sync.Mutex
	live, held, removed bool
}

func newRelaunchReed(skill *skillReed) *relaunchReed {
	return &relaunchReed{skillReed: skill, live: true}
}

func (r *relaunchReed) Status() (reedengine.StatusResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.removed {
		return reedengine.StatusResult{}, nil
	}
	return reedengine.StatusResult{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: r.live, Held: r.held}}}, nil
}

func (r *relaunchReed) RemoveStrand(guid string, recursive bool) (reedengine.Removed, error) {
	removed, err := r.fakeReed.RemoveStrand(guid, recursive)
	r.mu.Lock()
	r.removed = true
	r.mu.Unlock()
	return removed, err
}

func (r *relaunchReed) EndStrandProcess(guid string) error {
	err := r.fakeReed.EndStrandProcess(guid)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil || r.endLeavesDead {
		r.live, r.held = false, true
	}
	return err
}

func (r *relaunchReed) RelaunchStrand(guid string, spec reedengine.RelaunchSpec) error {
	if r.beforeRelaunch != nil {
		r.beforeRelaunch()
	}
	if err := r.fakeReed.RelaunchStrand(guid, spec); err != nil {
		return err
	}
	r.mu.Lock()
	r.live, r.held = true, false
	r.mu.Unlock()
	if list, ok := strings.CutPrefix(spec.Cmd, "LOAD:"); ok {
		if err := r.skillReed.playLoad(list); err != nil {
			return err
		}
	}
	if r.onRelaunch != nil {
		r.onRelaunch()
	}
	return nil
}

func (r *relaunchReed) stranded() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.removed
}

var _ ReedOps = (*relaunchReed)(nil)

// reactingReed is a fake reed that runs react after each line typed into its pane, as the agent's answer to it.
// Its first failSends sends fail before any line is typed.
type reactingReed struct {
	*echoReed

	react     func()
	failSends int
}

func (r *reactingReed) SendText(guid, text string, submit bool) error {
	if r.failSends > 0 {
		r.failSends--
		return errors.New("pane busy")
	}
	if err := r.echoReed.SendText(guid, text, submit); err != nil {
		return err
	}
	r.react()
	return nil
}

// echoReed is a fakeReed whose pane shows every text typed into it after the input prompt.
type echoReed struct {
	*fakeReed

	pane  string
	typed []string
	// sendFailures is how many leading SendText calls fail before the rest succeed.
	sendFailures int
}

func (r *echoReed) CapturePane(string) (string, error) { return r.pane, nil }

func (r *echoReed) SendText(guid, text string, submit bool) error {
	if r.sendFailures > 0 {
		r.sendFailures--
		return errors.New("pane gone")
	}
	if err := r.fakeReed.SendText(guid, text, submit); err != nil {
		return err
	}
	r.pane += " " + text
	r.typed = append(r.typed, text)
	return nil
}

// turnStartReed records a turn start carrying each typed text as its instruction, as a provider's hook does on submit.
type turnStartReed struct {
	*echoReed
	eventsPath string
}

func (r *turnStartReed) SendText(guid, text string, submit bool) error {
	if err := r.echoReed.SendText(guid, text, submit); err != nil {
		return err
	}
	f, err := os.OpenFile(r.eventsPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("START:" + text + "\n")
	return err
}

// activityReed is an echoReed whose operator-activity reading is scripted: a send is held while active answers true.
type activityReed struct {
	*echoReed
	active func() bool
}

func (r *activityReed) OperatorActive(guid string) (bool, time.Duration, error) {
	if r.active() {
		return true, 5 * time.Second, nil
	}
	return r.echoReed.OperatorActive(guid)
}

// framedReed wraps a pane reed so that its capture returns the fixed frame while one is set.
type framedReed struct {
	*tuiReed

	frame string
}

func (r *framedReed) CapturePane(guid string) (string, error) {
	if r.frame != "" {
		return r.frame, nil
	}
	return r.tuiReed.CapturePane(guid)
}

var _ ReedOps = (*framedReed)(nil)

// typedPaneReed is a fakeReed whose pane shows every line typed into it, so each send is confirmed.
// It records the elapsed run time and the text of each deadline line typed.
type typedPaneReed struct {
	*fakeReed
	elapsed func() time.Duration
	pane    string
	typedAt []time.Duration
	typed   []string
}

func (r *typedPaneReed) SendText(guid, text string, submit bool) error {
	r.pane += "\n" + text
	if strings.HasPrefix(text, "[lym] This session is stopped ") {
		r.typedAt = append(r.typedAt, r.elapsed())
		r.typed = append(r.typed, text)
	}
	return r.fakeReed.SendText(guid, text, submit)
}

func (r *typedPaneReed) CapturePane(string) (string, error) { return r.pane, nil }

// swallowingReed is a fakeReed whose pane reads busy until idleAt and idle after.
// It shows the last text that landed.
// The first swallow SendText calls land nowhere, as when a provider TUI drops the input.
type swallowingReed struct {
	*fakeReed

	clock   Clock
	idleAt  time.Time
	swallow int
	landed  string
}

func (r *swallowingReed) SendText(guid, text string, submit bool) error {
	if err := r.fakeReed.SendText(guid, text, submit); err != nil {
		return err
	}
	if r.swallow > 0 {
		r.swallow--
		return nil
	}
	r.landed = text
	return nil
}

func (r *swallowingReed) CapturePane(string) (string, error) {
	if r.clock.Now().Before(r.idleAt) {
		return "working", nil
	}
	return "IDLE\n" + r.landed, nil
}

// busyPaneReed is a fakeReed whose pane reads mid-turn while busy is set.
// Otherwise the pane reads idle and shows the last text typed into it, so a send confirms.
type busyPaneReed struct {
	*fakeReed
	busy atomic.Bool
}

func (r *busyPaneReed) CapturePane(string) (string, error) {
	if r.busy.Load() {
		return "RUNNING", nil
	}
	r.fakeReed.mu.Lock()
	defer r.fakeReed.mu.Unlock()
	typed := ""
	if n := len(r.fakeReed.SendTextCalls); n > 0 {
		typed = r.fakeReed.SendTextCalls[n-1].Text
	}
	return "IDLE\n" + typed, nil
}

var _ ReedOps = (*busyPaneReed)(nil)

// pasteLoadReed is a skillReed that plays a skill-load turn when a load message is pasted.
// The paste path never reaches SendText, so the load turn is played here instead.
// onPaste runs before each paste is recorded.
type pasteLoadReed struct {
	*skillReed

	onPaste func(text string)
}

func (r *pasteLoadReed) PasteSubmit(guid, text string, submit bool) error {
	if r.onPaste != nil {
		r.onPaste(text)
	}
	if err := r.skillReed.PasteSubmit(guid, text, submit); err != nil {
		return err
	}
	if list, ok := strings.CutPrefix(text, "LOAD:"); ok {
		return r.playLoad(list)
	}
	return nil
}

// paneReed is a fakeReed whose pane shows every text typed so far,
// so each Send's delivery check passes whatever order sends arrive in.
// Every call yields the processor first, so an unordered pair of sends would interleave.
// onFirstKey, when set, runs once, as the first key is sent.
type paneReed struct {
	*fakeReed
	onFirstKey func()
	firstKey   sync.Once
}

func (p *paneReed) SendKey(guid, key string) error {
	if p.onFirstKey != nil {
		p.firstKey.Do(p.onFirstKey)
	}
	runtime.Gosched()
	return p.fakeReed.SendKey(guid, key)
}

func (p *paneReed) SendText(guid, text string, submit bool) error {
	runtime.Gosched()
	return p.fakeReed.SendText(guid, text, submit)
}

func (p *paneReed) CapturePane(guid string) (string, error) {
	runtime.Gosched()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.CallLog = append(p.CallLog, "CapturePane")
	lines := []string{"idle pane"}
	for _, call := range p.SendTextCalls {
		lines = append(lines, "❯ "+call.Text)
	}
	return strings.Join(lines, "\n"), nil
}

// typedCalls returns the pane-typing calls in the reed's call log, in order.
func (p *paneReed) typedCalls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var typed []string
	for _, call := range p.CallLog {
		if strings.HasPrefix(call, "SendKey:") || strings.HasPrefix(call, "SendText:") {
			typed = append(typed, call)
		}
	}
	return typed
}

// pasteLineReed is a fakeReed that appends line to the events file after every paste.
// The provider's hook appends such a line when a pasted command restarts the session.
// An empty line appends nothing.
// A non-nil onPaste runs after every paste, before the line is appended.
type pasteLineReed struct {
	*fakeReed

	eventsPath string
	line       string
	onPaste    func()
}

func (r *pasteLineReed) PasteSubmit(guid, text string, submit bool) error {
	err := r.fakeReed.PasteSubmit(guid, text, submit)
	if r.onPaste != nil {
		r.onPaste()
	}
	if r.line == "" {
		return err
	}
	file, openErr := os.OpenFile(r.eventsPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if openErr != nil {
		return openErr
	}
	defer file.Close()
	if _, writeErr := file.WriteString(r.line + "\n"); writeErr != nil {
		return writeErr
	}
	return err
}

// keyTimesReed records the clock time of every SendKey call.
// It fails the calls whose key is failKey, after recording them.
type keyTimesReed struct {
	*fakeReed
	clock   Clock
	failKey string
	times   []time.Time
}

func (r *keyTimesReed) SendKey(guid, key string) error {
	r.times = append(r.times, r.clock.Now())
	if key == r.failKey {
		return errors.New("tmux: send-keys failed")
	}
	return r.fakeReed.SendKey(guid, key)
}

var _ ReedOps = (*keyTimesReed)(nil)

// brokenRunRecordReed is a skillReed that, once a load turn is typed, replaces run.json with a non-empty directory,
// so the next save of the record fails.
type brokenRunRecordReed struct {
	*skillReed
}

func (r *brokenRunRecordReed) SendText(guid, text string, submit bool) error {
	if err := r.skillReed.SendText(guid, text, submit); err != nil {
		return err
	}
	if !strings.HasPrefix(text, "LOAD:") {
		return nil
	}
	record := filepath.Join(filepath.Dir(r.EventsPath()), runStateFileName)
	if err := os.Remove(record); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(record, "blocker"), 0o755); err != nil {
		return err
	}
	return nil
}

// captureReed is a skillReed whose captures a row scripts.
// A non-empty styled is what CapturePaneStyled answers.
// A plain capture fails once the clock has reached a non-zero failFrom.
type captureReed struct {
	*skillReed
	styled   string
	clock    Clock
	failFrom time.Time
}

func (r *captureReed) CapturePane(guid string) (string, error) {
	if !r.failFrom.IsZero() && !r.clock.Now().Before(r.failFrom) {
		return "", errors.New("pane gone")
	}
	return r.skillReed.CapturePane(guid)
}

func (r *captureReed) CapturePaneStyled(guid string) (string, error) {
	if r.styled != "" {
		return r.styled, nil
	}
	return r.skillReed.CapturePaneStyled(guid)
}

// promptTurnStartReed is a skillReed whose typed prompt starts a turn when turnStarts is set.
// The turn start is what a provider's hook records on submit.
type promptTurnStartReed struct {
	*skillReed
	prompt     string
	turnStarts bool
}

func (r *promptTurnStartReed) SendText(guid, text string, submit bool) error {
	if err := r.skillReed.SendText(guid, text, submit); err != nil {
		return err
	}
	if r.turnStarts && text == r.prompt {
		return r.appendEvents("START\n")
	}
	return nil
}

// stopReed is a reactingReed whose status drops the strand once the strand was removed.
type stopReed struct {
	*reactingReed
}

func (r *stopReed) Status() (reedengine.StatusResult, error) {
	if len(r.RemoveStrandCalls) > 0 {
		return reedengine.StatusResult{}, nil
	}
	return r.reactingReed.Status()
}

// noInputBoxStep is one change a test makes to the pane and the events file once the clock reaches at.
// picker replaces the pane's picker, so an empty one shows the input box.
// line is appended to the events file when non-empty.
type noInputBoxStep struct {
	at     time.Duration
	picker string
	line   string
}

// scriptedReplyProbe is a reply probe whose answer a test changes between ticks.
// It records the strands it was asked about.
type scriptedReplyProbe struct {
	mu      sync.Mutex
	awaits  bool
	err     error
	strands []string
}

func (p *scriptedReplyProbe) probe(strand string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.strands = append(p.strands, strand)
	return p.awaits, p.err
}

func (p *scriptedReplyProbe) set(awaits bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.awaits = awaits
}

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
