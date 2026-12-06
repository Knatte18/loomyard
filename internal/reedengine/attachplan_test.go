// attachplan_test.go pins how AttachArgv's selection and size warning depend on the attached clients.
// They also depend on the follow state.
// The scripted tmux fake answers the client listing and the follow read, and the captured log shows the warnings.

package reedengine

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAttachArgv_SelectionAndSizeWarningByOtherClients pins the argv and the warning per client listing and follow state.
// With no other client the agent's window is selected and the follow state is not read.
// An unknown client size still selects, and warns of no mismatch.
// Beside a client of another size the selection is kept while follow is unset and one warning names that client's size.
// Beside a client of the told size it is dropped while follow reads off, with no warning.
// Attach never writes the follow state.
// It captures the process-global logger, so it does not call t.Parallel.
func TestAttachArgv_SelectionAndSizeWarningByOtherClients(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name            string
		clients, follow string
		cols, rows      int
		wantSelection   bool
		wantFollowReads int
		wantWarning     []string
	}{
		{name: "NoOtherClientSelectsTheAgentWindow", cols: 80, rows: 24, wantSelection: true},
		{name: "UnknownClientSizeSelectsTheAgentWindow", cols: 0, rows: 0, wantSelection: true},
		{
			name: "AnotherClientOfAnotherSizeWithFollowUnsetSelectsAndWarnsOfItsSize", clients: "tty0 100 30",
			cols: 80, rows: 24, wantSelection: true, wantFollowReads: 1,
			wantWarning: []string{"client=tty0", "clientWidth=100", "clientHeight=30"},
		},
		{
			name: "AnotherClientOfTheToldSizeWithFollowOffAppendsNothing", clients: "tty0 80 24", follow: "off",
			cols: 80, rows: 24, wantFollowReads: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			strands, windows, panes := relevantWindowFixture()
			e, fake := newAttachTestEngine(t, strands)
			fake.answer("list-windows", windows, nil)
			fake.answerWindowPanes(panes, nil)
			fake.answer("list-clients", tt.clients, nil)
			fake.answerFormat("#{@lym_follow}", tt.follow, nil)
			logs := logcapture.CaptureVerbose(t)

			got := e.AttachArgv(tt.cols, tt.rows)

			want := wantBareAttachArgv(e)
			if tt.wantSelection {
				want = append(want, ";", "select-window", "-t", "@2")
			}
			if !slices.Equal(got, want) {
				t.Errorf("AttachArgv(%d, %d) = %v, want %v", tt.cols, tt.rows, got, want)
			}
			followReads := 0
			for _, call := range fake.Calls() {
				if call[0] == "set-option" && slices.Contains(call, "@lym_follow") {
					t.Errorf("attach issued %v, want it never to write the follow state", call)
				}
				if call[0] == "display-message" && call[len(call)-1] == "#{@lym_follow}" {
					followReads++
				}
			}
			if followReads != tt.wantFollowReads {
				t.Errorf("follow reads = %d, want %d", followReads, tt.wantFollowReads)
			}
			var warnings []string
			for _, line := range strings.Split(logs.String(), "\n") {
				if strings.Contains(line, "reed: another client is attached") {
					warnings = append(warnings, line)
				}
			}
			if wantWarnings := min(len(tt.wantWarning), 1); len(warnings) != wantWarnings {
				t.Fatalf("warnings = %q, want %d", warnings, wantWarnings)
			}
			for _, part := range tt.wantWarning {
				if !strings.Contains(warnings[0], part) {
					t.Errorf("warning = %q, want it to contain %q", warnings[0], part)
				}
			}
		})
	}
}
