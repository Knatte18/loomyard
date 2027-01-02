// fakeengine_test.go implements fakeEngine, the base test double for an engine,
// and the engines that differ from it only in the requirements they meet.
// fakeEngine asserts nothing itself; tests inspect its recorded calls.

package shuttleengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
)

// fakeEngine is a hermetic Engine double.
// Prepare returns a canned Launch and writes no files,
// so a test that needs events seeds events.jsonl itself.
// ParseEvents reads a newline-delimited fixture.
// A line "STOP:<message>" becomes an EventStop with Message set to <message>.
// A line "ASK:<question>" becomes an EventAsk with Message set to <question>.
// Any other line (blank, or missing either prefix) is skipped:
// a real engine's parser must be lenient about partial appends.
// Startup replays StartupScript in FIFO order, and the last entry stays once the script drains.
// An empty script always reports StartupPending.
// InterruptSequence returns a fixed choreography, not a scripted one.
// Every pane reads idle with an empty input box, so a paste lands at once, and no session command has a choreography.
// It implements InterruptGuard: a capture shows a running turn when it contains "RUNNING",
// and the interrupt settle is Settle.
type fakeEngine struct {
	mu sync.Mutex

	// Settle is the interrupt settle delay the fake reports.
	Settle time.Duration

	PrepareLaunch Launch
	PrepareErr    error
	// PrepareHook, when set, runs inside Prepare with the run directory before it returns,
	// so a test can plant on-disk state, such as a run.json directory that makes the later run-state save fail.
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
	// mu guards it, because TrustDismissSequence is called from another goroutine.
	trustDismissCaptures []string

	StartupScript []StartupState
	StartupCalls  []string

	// AuditForksResult is returned by AuditForks whenever AuditForksErr is nil.
	// AuditForksCalls records every (sessionIDs, workdir) pair AuditForks was called with.
	AuditForksResult ForkAudit
	AuditForksErr    error
	AuditForksCalls  []sessionsReadCall
}

// sessionsReadCall is one read of a run's sessions that a fake engine was asked for.
type sessionsReadCall struct {
	SessionIDs []string
	Workdir    string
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

// InterruptSequence returns the fixed single-Escape interrupt choreography,
// so a test can assert against it directly.
func (e *fakeEngine) InterruptSequence() []PaneInput {
	return []PaneInput{{Key: "Escape"}}
}

func (e *fakeEngine) RunningTurn(capture string) bool { return strings.Contains(capture, "RUNNING") }

func (e *fakeEngine) InterruptSettle() time.Duration { return e.Settle }

var _ InterruptGuard = (*fakeEngine)(nil)

// TrustDismissSequence records the capture it was handed.
// It returns the trust dismissal, a single Enter unless TrustDismissInputs scripts another.
// The recording lets a wait-loop test prove it was handed the capture Startup classified, not a stale or empty one.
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

func (e *fakeEngine) PasteSubmits() bool { return true }

// OwnPastePlaceholder reports whether boxText is the placeholder a fake pane makes of a paste of text.
func (e *fakeEngine) OwnPastePlaceholder(boxText, text string) bool {
	return boxText == pastePlaceholder && len([]rune(text)) >= pasteCollapseRunes
}

func (e *fakeEngine) InputBoxText(string) (string, bool) { return "", true }

func (e *fakeEngine) SubmitSettle() time.Duration { return 0 }

func (e *fakeEngine) ContextTokens(Event) ContextReading { return ContextReading{} }

func (e *fakeEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	return CompactionBoundary{}, false
}

func (e *fakeEngine) IdleSession(string) bool { return true }

func (e *fakeEngine) PaneTooShort(string) bool { return false }

func (e *fakeEngine) ClearSessionSequence() []PaneInput { return nil }

func (e *fakeEngine) CompactSessionSequence(string) []PaneInput { return nil }

func (e *fakeEngine) ReloadPluginsSequence() []PaneInput { return nil }

// KeepWarmCaps answers zero caps and no error, so no test-built gate or wait keeps a session warm.
func (e *fakeEngine) KeepWarmCaps(role string) (time.Duration, time.Duration, error) {
	return 0, 0, nil
}

// AuditForks records the (sessionIDs, workdir) it was called with and returns the canned result and error.
func (e *fakeEngine) AuditForks(sessionIDs []string, workdir string) (ForkAudit, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.AuditForksCalls = append(e.AuditForksCalls, sessionsReadCall{sessionIDs, workdir})
	if e.AuditForksErr != nil {
		return ForkAudit{}, e.AuditForksErr
	}
	return e.AuditForksResult, nil
}

var _ Engine = (*fakeEngine)(nil)

// readyStart scripts reed and engine so a Start through the pair resolves its startup step ready on the first probe.
// It makes reed's StatusQueue report reed.AddStrandResult.GUID live with a non-empty PaneID.
// It makes engine's StartupScript report StartupReady.
// It sets each only when that one is empty, so a test's own liveness and startup answers are kept.
// A non-blocking Start needs both too, though it reads neither value:
// a gated start probes the pane before it returns a handle.
func readyStart(reed *fakeReed, engine *fakeEngine) {
	if len(reed.StatusQueue) == 0 {
		reed.StatusQueue = []reedengine.StatusResult{liveStatus(reed.AddStrandResult.GUID, "%1")}
	}
	if len(engine.StartupScript) == 0 {
		engine.StartupScript = []StartupState{StartupReady}
	}
}

// bareEngine offers the Engine methods of the rig engine it embeds and no optional capability.
type bareEngine struct {
	Engine
}

// auditlessForkEngine meets the forks requirement and offers no other capability, so it has no fork audit.
type auditlessForkEngine struct {
	bareEngine
}

func (auditlessForkEngine) Supports(req Requirement) bool { return req == RequirementForks }

// backgroundWakeEngine is an engine meeting RequirementBackgroundWake and no other requirement.
type backgroundWakeEngine struct{ bareEngine }

func (backgroundWakeEngine) Supports(req Requirement) bool { return req == RequirementBackgroundWake }

// supportingEngine is a fakeEngine plus the RequirementSupporter capability over a scripted requirement set.
type supportingEngine struct {
	*fakeEngine

	supported []Requirement
}

func (e supportingEngine) Supports(req Requirement) bool { return slices.Contains(e.supported, req) }
