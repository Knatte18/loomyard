// bootwindowlog_test.go pins that a failed or malformed read of the first window of a fresh boot logs no Info line.
// It runs against the scripted fake tmux and needs no live server.

package reedengine

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLogBootWindow_LogsNoInfoLineOnAFailedOrMalformedRead pins the absence of the boot-window Info line.
// A failed read and a single-token answer both log none.
// It reads the logger's output through logcapture, which is process-global, so it does not call t.Parallel.
func TestLogBootWindow_LogsNoInfoLineOnAFailedOrMalformedRead(t *testing.T) {
	tiergate.Require(t, 0)
	const infoLine = "reed: opened the session's first window"
	tests := []struct {
		name string
		out  string
		err  error
	}{
		{"AFailedReadLogsNoInfoLine", "@0 %1 bash\n", errors.New("display-message failed")},
		{"ASingleTokenLogsNoInfoLine", "@0\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.CaptureVerbose(t)
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answerFormat(bootWindowFormat, tt.out, tt.err)

			e.logBootWindowLocked()

			if got := logs.String(); strings.Contains(got, infoLine) {
				t.Errorf("logBootWindowLocked() logged %q for answer %q, err %v; want no Info line\nlogs: %s", infoLine, tt.out, tt.err, got)
			}
		})
	}
}
