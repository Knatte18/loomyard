// fakereed_test.go implements fakeReed, the base test double for the strand and pane operations.
// It asserts nothing itself; tests inspect its recorded calls.

package shuttleengine

import (
	"fmt"
	"sync"
	"time"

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
	OnEndStrandProcess  func()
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

// addStrand records the call and returns the scripted strand or error.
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

func (m *fakeReed) RemoveStrand(guid string, recursive bool, _ string) (reedengine.Removed, error) {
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

func (m *fakeReed) StrandLossCause(string) string { return "the strand is not scripted" }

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
	return nil
}

func (m *fakeReed) SendKey(guid, key string) error {
	err := m.sendKey(guid, key)
	if m.OnSendKey != nil {
		m.OnSendKey(key)
	}
	return err
}

// sendKey records the call and returns the scripted error.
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

func (m *fakeReed) PaneSize(guid string) (width, height int, err error) {
	return 53, 50, nil
}

// CapturePaneStyled answers from the same capture queues, logging its own name.
func (m *fakeReed) CapturePaneStyled(guid string) (string, error) {
	return m.capture("CapturePaneStyled")
}

// capture records the call under logTag and returns the scripted capture or error.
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

var _ ReedOps = (*fakeReed)(nil)
