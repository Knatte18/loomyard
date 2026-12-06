// bootwindowlog_test.go pins the Info line that names the first window of a fresh boot.
// It also pins that a failed or malformed read of that window logs no Info line.
// It runs against the scripted fake tmux and needs no live server.

package reedengine

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLogBootWindow_LogsTheWindowPaneAndNameOrNoInfoLine pins the boot-window Info line.
// Three tokens log the window id, the pane id and the name, and a name with spaces stays one field.
// A failed read and a single-token answer both log none.
// It reads the logger's output through logcapture, which is process-global, so it does not call t.Parallel.
func TestLogBootWindow_LogsTheWindowPaneAndNameOrNoInfoLine(t *testing.T) {
	tiergate.Require(t, 0)
	const infoLine = "reed: opened the session's first window"
	tests := []struct {
		name string
		out  string
		err  error
		// wantFields are the fields the Info line carries; none means the line is absent.
		wantFields []string
	}{
		{"ThreeFieldsAreLogged", "@0 %1 bash\n", nil, []string{"window=@0", "pane=%1", "name=bash"}},
		{"ANameWithSpacesStaysOneField", "@3 %7 my shell\n", nil, []string{"window=@3", "pane=%7", `name="my shell"`}},
		{"AFailedReadLogsNoInfoLine", "@0 %1 bash\n", errors.New("display-message failed"), nil},
		{"ASingleTokenLogsNoInfoLine", "@0\n", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.CaptureVerbose(t)
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answerFormat(bootWindowFormat, tt.out, tt.err)

			e.logBootWindowLocked()

			got := logs.String()
			if hasLine := strings.Contains(got, infoLine); hasLine != (len(tt.wantFields) > 0) {
				t.Fatalf("logBootWindowLocked() logged the Info line = %v for answer %q, err %v\nlogs: %s", hasLine, tt.out, tt.err, got)
			}
			for _, field := range tt.wantFields {
				if !strings.Contains(got, field) {
					t.Errorf("logBootWindowLocked() logs lack %s\nlogs: %s", field, got)
				}
			}
		})
	}
}
