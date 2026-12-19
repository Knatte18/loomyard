// follow_test.go pins the window a follow jump chooses from a session's panes.
// It also pins FollowRun's writes and logs, and the told-geometry jump against answers a real tmux does not give:
// the exact commands it issues and the errors its failing commands return, through TmuxCmd's execHook seam.
// The unexported test functions are subtests of the verb-family tests in verbfamilies_test.go.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFollowTargetWindow pins the window a follow jump lands on.
// That is the newest live agent, else the lowest-index overview, else none.
func TestFollowTargetWindow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		panes []followPane
		want  string
	}{
		{
			"NewestLiveAgentWinsOverOlderAgentDeadNewerAgentOverviewAndNonOwnWindow",
			[]followPane{
				{WindowID: "@0", Index: 0},
				{WindowID: "@1", Index: 1, Own: true},
				{WindowID: "@2", Index: 2, Own: true},
				{WindowID: "@3", Index: 3, Own: true, Overview: true},
				{WindowID: "@4", Index: 4, Own: true, Dead: true},
				{WindowID: "@5", Index: 5},
			},
			"@2",
		},
		{
			"NoLiveAgentSelectsTheOverview",
			[]followPane{{WindowID: "@1", Index: 1, Own: true, Overview: true}, {WindowID: "@2", Index: 2, Own: true, Dead: true}},
			"@1",
		},
		{
			"NoLiveAgentSelectsTheLowestIndexOverviewOfTwo",
			[]followPane{{WindowID: "@2", Index: 2, Own: true, Overview: true}, {WindowID: "@1", Index: 1, Own: true, Overview: true}},
			"@1",
		},
		{"NeitherAgentNorOverviewSelectsNothing", []followPane{{WindowID: "@0", Index: 0}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := followTargetWindow(tt.panes); got != tt.want {
				t.Errorf("followTargetWindow(%+v) = %q, want %q", tt.panes, got, tt.want)
			}
		})
	}
}

// testFollowRun pins what FollowRun writes and selects, and what it logs when a step fails.
// It turns follow on and selects the relevant window;
// a failed option write is warned and the select still runs, and a failed window listing selects nothing.
// A session that is gone is an error that writes and selects nothing.
// It captures the process-global logger, so it does not run in parallel.
func testFollowRun(t *testing.T) {
	tests := []struct {
		name       string
		noSession  bool
		setErr     error
		windowsErr error

		wantErr    error
		wantWarn   string
		wantSet    bool
		wantSelect string
	}{
		{name: "TurnsFollowOnAndSelectsTheNewestLiveAgent", wantSet: true, wantSelect: "@2"},
		{
			name: "AFailedOptionWriteIsWarnedAndTheSelectStillRuns", setErr: errors.New("write refused"),
			wantSet: true, wantWarn: "could not turn the follow state on", wantSelect: "@2",
		},
		{
			name: "AFailedWindowListingIsWarnedAndSelectsNothing", windowsErr: errors.New("list refused"),
			wantSet: true, wantWarn: "could not list the session's windows",
		},
		{name: "NoSessionIsAnErrorThatWritesAndSelectsNothing", noSession: true, wantErr: ErrNoSession},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			strands, windows, panes := relevantWindowFixture()
			e, fake := newAttachTestEngine(t, strands)
			fake.answer("list-windows", windows, tt.windowsErr)
			fake.answerWindowPanes(panes, nil)
			fake.answer("set-option", "", tt.setErr)
			if tt.noSession {
				fake.answer("has-session", "", exitCodeErr{code: 1})
				fake.mustNotCall("set-option", "select-window")
			}
			buf := logcapture.CaptureVerbose(t)

			err := e.FollowRun()

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("FollowRun() = %v, want %v", err, tt.wantErr)
			}
			var wantSets [][]string
			if tt.wantSet {
				wantSets = [][]string{{"set-option", "-t", exactSessionWindowTarget(e.SessionName()), followSessionOption, "on"}}
			}
			if got := fake.ArgvFor("set-option"); !slices.EqualFunc(got, wantSets, slices.Equal[[]string]) {
				t.Errorf("set-option calls = %v, want %v", got, wantSets)
			}
			var wantSelects [][]string
			if tt.wantSelect != "" {
				wantSelects = [][]string{{"select-window", "-t", tt.wantSelect}}
			}
			if got := fake.ArgvFor("select-window"); !slices.EqualFunc(got, wantSelects, slices.Equal[[]string]) {
				t.Errorf("select-window calls = %v, want %v", got, wantSelects)
			}
			if got := strings.Contains(buf.String(), "level=WARN"); got != (tt.wantWarn != "") {
				t.Errorf("a Warn was logged = %v, want %v; log:\n%s", got, tt.wantWarn != "", buf.String())
			}
			if tt.wantWarn != "" && !strings.Contains(buf.String(), tt.wantWarn) {
				t.Errorf("log output = %q, want it to contain %q", buf.String(), tt.wantWarn)
			}
		})
	}
}

// testFollowSessionVia pins the commands followSessionVia issues for an unparsable listing and for each failing command.
// It also pins the error each failed command returns.
// The listing lines are followTargetFormat lines: window id, window index, own flag, overview flag, pane dead flag.
func testFollowSessionVia(t *testing.T) {
	const session = "tc-session"
	list := func(session string) []string {
		return []string{"list-panes", "-s", "-t", "=" + session, "-F", followTargetFormat}
	}
	setOn := func(session string) []string {
		return []string{"set-option", "-t", "=" + session + ":", "@lym_follow", "on"}
	}
	selectWindow := func(window string) []string { return []string{"select-window", "-t", window} }
	tests := []struct {
		name      string
		session   string
		listing   string
		listErr   error
		setErr    error
		selectErr error
		wantCalls func(session string) [][]string
		wantErr   []string
	}{
		{
			name:    "UnparsableLinesAreSkippedAndTheRestStillDecides",
			session: session,
			listing: "garbage\n@x notanumber 1 0 0\n@1 1 1 0 0\n",
			wantCalls: func(s string) [][]string {
				return [][]string{list(s), setOn(s), selectWindow("@1")}
			},
		},
		{
			name:    "FailingOptionWriteSelectsNothing",
			session: session,
			listing: "@1 1 1 0 0\n",
			setErr:  errors.New("option refused"),
			wantCalls: func(s string) [][]string {
				return [][]string{list(s), setOn(s)}
			},
			wantErr: []string{`session "tc-session"`, "option refused"},
		},
		{
			name:    "UnknownSessionFailsBeforeAnyWrite",
			session: session,
			listErr: errors.New("can't find session"),
			wantCalls: func(s string) [][]string {
				return [][]string{list(s)}
			},
			wantErr: []string{`session "tc-session"`, "can't find session"},
		},
		{
			name:    "NoRelevantWindowTurnsFollowOnAndSelectsNothing",
			session: session,
			listing: "@0 0 0 0 0\n",
			wantCalls: func(s string) [][]string {
				return [][]string{list(s), setOn(s)}
			},
		},
		{
			name:      "FailingSelectNamesTheWindowAfterTheOptionWrite",
			session:   session,
			listing:   "@1 1 1 0 0\n",
			selectErr: errors.New("select refused"),
			wantCalls: func(s string) [][]string {
				return [][]string{list(s), setOn(s), selectWindow("@1")}
			},
			wantErr: []string{"@1", "select refused"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cmd := newTmuxCmdForSocketPath("tmux", "/tmp/sock")
			fake := installFakeTmuxOn(t, &cmd)
			fake.answer(sessionListVerb, tt.listing, tt.listErr)
			fake.answer("set-option", "", tt.setErr)
			fake.answer("select-window", "", tt.selectErr)

			err := followSessionVia(cmd, tt.session)

			if len(tt.wantErr) == 0 && err != nil {
				t.Fatalf("followSessionVia() error = %v, want nil", err)
			}
			if len(tt.wantErr) > 0 && err == nil {
				t.Fatalf("followSessionVia() = nil, want an error containing %q", tt.wantErr)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("followSessionVia() error = %q, want it to contain %q", err, want)
				}
			}
			if want := tt.wantCalls(tt.session); !slices.EqualFunc(fake.Calls(), want, slices.Equal[[]string]) {
				t.Errorf("tmux calls = %v, want %v", fake.Calls(), want)
			}
		})
	}
}
