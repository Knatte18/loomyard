// hookread_test.go pins the exit decisions of the hidden hook-read and hook-wait verbs.
// It also pins hook-wait's wake.

package creelcli

import (
	"bytes"
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHookVerbDecisions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	t.Run("HookWaitExit", testHookWaitExit)
	t.Run("WakeSession", testWakeSession)
	t.Run("HookReadExit", testHookReadExit)
}

func testHookWaitExit(t *testing.T) {
	t.Parallel()
	failure := errors.New("creel: the daemon refused the confirmation")
	unsent := &sendError{creelengine.ErrAckUnsent}
	tests := []struct {
		name       string
		wroteLines bool
		err        error
		want       int
	}{
		{"LinesWrittenAndConfirmed", true, nil, 2},
		{"LinesWrittenAndTheConfirmationRefusedOrLost", true, failure, 2},
		{"LinesWrittenAndTheAckUnsent", true, unsent, 0},
		{"LinesNotWritten", false, failure, 0},
		{"NothingWrittenAndNoError", false, nil, 0},
		{"TheAckUnsentWithNoLinesWritten", false, unsent, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := hookWaitExit(2, tt.wroteLines, tt.err); got != tt.want {
				t.Errorf("hookWaitExit(2, %v, %v) = %d; want %d", tt.wroteLines, tt.err, got, tt.want)
			}
		})
	}
}

// rewakeRenderer is a test engine that wakes the session through its hook exit.
type rewakeRenderer struct{}

func (rewakeRenderer) HookInput([]byte) (shuttleengine.HookInput, error) {
	return shuttleengine.HookInput{}, nil
}

func (rewakeRenderer) HookOutput(shuttleengine.HookEvent, string, string) ([]byte, error) {
	return nil, nil
}

// RewakeOutput returns the text followed by a newline, with wake code 2.
func (rewakeRenderer) RewakeOutput(text string) ([]byte, int) { return []byte(text + "\n"), 2 }

// queueingRenderer is a test engine that wakes the session itself through WakeIdle.
type queueingRenderer struct {
	rewakeRenderer
	err     error
	payload string
	text    string
}

// WakeIdle records the payload and text it is given, and returns the error it was built with.
func (r *queueingRenderer) WakeIdle(payload []byte, text string) error {
	r.payload, r.text = string(payload), text
	return r.err
}

func testWakeSession(t *testing.T) {
	t.Parallel()
	payload, mail := []byte(`{"session_id":"thread-1"}`), "[creel] #1\n[creel] #2"
	failure := errors.New("codex queue failed")
	tests := []struct {
		name       string
		renderer   shuttleengine.ToolBoundaryContextRenderer
		wantCode   int
		wantStderr string
		wantErr    error
		wantWaked  bool
	}{
		{name: "WokenByTheHookExit", renderer: rewakeRenderer{}, wantCode: 2, wantStderr: mail + "\n"},
		{name: "WakesItself", renderer: &queueingRenderer{}, wantWaked: true},
		{name: "WakeFails", renderer: &queueingRenderer{err: failure}, wantErr: failure, wantWaked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			code, err := wakeSession(tt.renderer, payload, mail, &stderr)
			if code != tt.wantCode || !errors.Is(err, tt.wantErr) || stderr.String() != tt.wantStderr {
				t.Errorf("wakeSession() = %d, %v with stderr %q; want %d, %v with stderr %q", code, err, stderr.String(), tt.wantCode, tt.wantErr, tt.wantStderr)
			}
			if queueing, ok := tt.renderer.(*queueingRenderer); ok && (queueing.payload != string(payload) || queueing.text != mail) {
				t.Errorf("WakeIdle got (%q, %q); want (%q, %q)", queueing.payload, queueing.text, payload, mail)
			}
		})
	}
}

// sendError wraps a failed write of the acknowledgement.
type sendError struct{ err error }

// Error returns the wrapped error's text, prefixed with `write failed:`.
func (e *sendError) Error() string { return "write failed: " + e.err.Error() }

// Unwrap returns the wrapped error.
func (e *sendError) Unwrap() error { return e.err }

func testHookReadExit(t *testing.T) {
	t.Parallel()
	failure := errors.New("creel: the daemon failed")
	tests := []struct {
		name      string
		event     shuttleengine.HookEvent
		wrote     bool
		err       error
		wantCode  int
		wantPrint bool
	}{
		{"StopWroteTheMailAndTheAcknowledgementFailed", shuttleengine.HookEventStop, true, failure, 0, true},
		{"StopWroteTheMail", shuttleengine.HookEventStop, true, nil, 0, false},
		{"StopFailedBeforeTheWrite", shuttleengine.HookEventStop, false, failure, 1, true},
		{"StopClaimedNothing", shuttleengine.HookEventStop, false, nil, 1, false},
		{"ToolBoundaryClaimFailed", shuttleengine.HookEventToolBoundary, false, failure, 1, true},
		{"ToolBoundaryClaimedNothing", shuttleengine.HookEventToolBoundary, false, nil, 0, false},
		{"RefusedInput", "", false, failure, 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			code, printErr := hookReadExit(tt.event, tt.wrote, tt.err)
			if code != tt.wantCode || printErr != tt.wantPrint {
				t.Errorf("hookReadExit(%q, %v, %v) = (%d, %v); want (%d, %v)", tt.event, tt.wrote, tt.err, code, printErr, tt.wantCode, tt.wantPrint)
			}
		})
	}
}
