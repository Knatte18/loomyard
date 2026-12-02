// bootwindowlog_integration_test.go pins the Info line that names the first window of a session, read from a real tmux.

package reedengine

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLogBootWindow_NamesTheFirstWindowOfARealSession pins the Info line's window id, pane id and name.
// They are the ones tmux reports, and a window name with a space stays one field.
// It reads the logger's output through logcapture, which is process-global, so it does not call t.Parallel.
func TestLogBootWindow_NamesTheFirstWindowOfARealSession(t *testing.T) {
	tiergate.Require(t, 2)
	const infoLine = "reed: opened the session's first window"
	tests := []struct {
		name string
		// renameTo is the name the window is given first; empty keeps the name tmux chose.
		renameTo string
		// wantNameField is the expected name field; empty expects the name tmux reports, unquoted.
		wantNameField string
	}{
		{"ThreeFieldsAreLogged", "", ""},
		{"ANameWithSpacesStaysOneField", "my shell", `name="my shell"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSharedServerEngine(t)
			target := exactSessionWindowTarget(e.SessionName())
			if tt.renameTo != "" {
				mustTmuxOutput(t, e, "rename-window", "-t", target, tt.renameTo)
			}
			read := func(format string) string {
				t.Helper()
				return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", target, format))
			}
			wantNameField := tt.wantNameField
			if wantNameField == "" {
				wantNameField = "name=" + read("#{window_name}")
			}
			want := []string{"window=" + read("#{window_id}"), "pane=" + read("#{pane_id}"), wantNameField}
			logs := logcapture.CaptureVerbose(t)

			e.logBootWindowLocked()

			got := logs.String()
			if !strings.Contains(got, infoLine) {
				t.Fatalf("logBootWindowLocked() logs lack %q\nlogs: %s", infoLine, got)
			}
			for _, field := range want {
				if !strings.Contains(got, field) {
					t.Errorf("logBootWindowLocked() logs lack %s\nlogs: %s", field, got)
				}
			}
		})
	}
}
