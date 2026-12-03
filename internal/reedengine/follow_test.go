// follow_test.go pins the window a follow jump chooses from a session's panes.
// It also pins the told-geometry jump against answers a real tmux does not give:
// the exact commands it issues and the errors its failing commands return, through TmuxCmd's execHook seam.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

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

// TestFollowSessionVia pins the commands followSessionVia issues for an unparsable listing and for each failing command.
// It also pins the error each failed command returns.
// The listing lines are followTargetFormat lines: window id, window index, own flag, overview flag, pane dead flag.
func TestFollowSessionVia(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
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
