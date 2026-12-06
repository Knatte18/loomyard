// windoworder_test.go pins the window order's placements and the shell window check.
// The placements run over window listings in the format the session parser reads.
// The shell window check runs through OpenWindow and AttachArgv against the scripted multiplexer fake.
// The placements a real tmux lands are pinned by windoworder_integration_test.go.

package reedengine

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWindowOrder pins the placement of an own window, an overview window and a hidden window.
// An own window goes after its previous window, else before the shell window, else after the highest visible window.
// An overview goes by its order key, and a hidden window goes after the highest window.
func TestWindowOrder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const agentsBeforeShell = "@1 0 0 0 alpha\n@2 1 0 0 gamma\n@3 2 0 0 delta\n@0 3 0 0 shell\n"
	tests := []struct {
		name     string
		listing  string
		shell    string
		previous string
		// overview selects the overview placement, which reads the listing, the overview windows' keys and the new order.
		overview bool
		keys     map[string]int
		order    int
		// hidden selects the hidden window placement, which reads the listing alone.
		hidden bool
		want   []string
	}{
		{
			name:     "the overview goes before the lowest window, hidden ones included",
			listing:  "@4 3 0 0 explore\n@7 1 1 0 batten:one\n@2 5 0 0 shell\n",
			overview: true,
			want:     []string{"-b", "-t", "@7"},
		},
		{
			name:     "the overview with no window gives the plain form",
			overview: true,
		},
		{
			name:     "an overview with a lower key than the listed one goes before the lowest window",
			listing:  "@4 0 0 0 pawl\n@2 1 0 0 shell\n",
			overview: true,
			keys:     map[string]int{"@4": 1},
			order:    0,
			want:     []string{"-b", "-t", "@4"},
		},
		{
			name:     "an overview with a key equal to the last listed one goes after it",
			listing:  "@0 0 0 0 beam: prime\n@1 1 0 0 pawl\n@2 2 0 0 shell\n",
			overview: true,
			keys:     map[string]int{"@0": 0, "@1": 1},
			order:    1,
			want:     []string{"-a", "-t", "@1"},
		},
		{
			name:     "an overview between two keys goes after the lower one",
			listing:  "@0 0 0 0 beam: prime\n@1 1 0 0 pawl\n@2 2 0 0 shell\n",
			overview: true,
			keys:     map[string]int{"@0": 0, "@1": 1},
			order:    0,
			want:     []string{"-a", "-t", "@0"},
		},
		{
			name:     "a relaunch goes right after its previous window",
			listing:  agentsBeforeShell,
			shell:    "@0",
			previous: "@2",
			want:     []string{"-a", "-t", "@2"},
		},
		{
			name:     "a previous window the listing lacks falls back to just before the shell window",
			listing:  agentsBeforeShell,
			shell:    "@0",
			previous: "@9",
			want:     []string{"-b", "-t", "@0"},
		},
		{
			name:    "a shell window the listing lacks falls back to after the highest non-hidden window",
			listing: "@1 0 0 0 alpha\n@2 1 0 0 beta\n@5 2 1 0 batten:one\n",
			shell:   "@7",
			want:    []string{"-a", "-t", "@2"},
		},
		{
			name:    "no shell window goes after the highest non-hidden window",
			listing: "@0 0 0 0 explore\n@3 2 0 0 review\n@5 4 1 0 batten:one\n@1 1 0 0 plan\n",
			want:    []string{"-a", "-t", "@3"},
		},
		{
			name:    "a line it cannot parse is skipped",
			listing: "garbage\n@0 x 0 0 explore\n@2 1 0 0 plan\n",
			want:    []string{"-a", "-t", "@2"},
		},
		{
			name:    "no window gives the plain form",
			listing: "",
			shell:   "@0",
		},
		{
			name:    "only hidden windows give the plain form",
			listing: "@4 0 1 0 batten:one\n",
		},
		{
			name:    "a hidden window goes after the highest window, hidden ones included",
			listing: "@0 0 0 0 shell\n@5 1 1 0 batten:one\n",
			hidden:  true,
			want:    []string{"-a", "-t", "@5"},
		},
		{
			name:   "a hidden window with no window listed gives the plain form",
			hidden: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			windows := parseSessionWindows(tt.listing)
			var got []string
			switch {
			case tt.hidden:
				got = hiddenWindowInsertArgs(windows)
			case tt.overview:
				got = overviewWindowInsertArgs(windows, tt.keys, tt.order)
			default:
				got = ownWindowInsertArgs(windows, tt.shell, tt.previous)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("placement arguments = %v, want %v", got, tt.want)
			}
		})
	}

	t.Run("overviewWindowKeys maps an overview strand's pane to its window and order", func(t *testing.T) {
		t.Parallel()
		overview := func(order int) render.Display {
			return render.Display{Anchor: render.AnchorOverview, Order: order}
		}
		strands := []Strand{
			{GUID: "a", PaneID: "%1", Display: overview(0)},
			{GUID: "b", PaneID: "%2", Display: overview(1)},
			{GUID: "agent", PaneID: "%3", Display: render.Display{Anchor: render.AnchorOwnWindow}},
			{GUID: "unlaunched", Display: overview(2)},
			{GUID: "unlisted", PaneID: "%9", Display: overview(3)},
		}
		windowByPane := map[string]string{"%1": "@1", "%2": "@2", "%3": "@3"}
		want := map[string]int{"@1": 0, "@2": 1}
		if got := overviewWindowKeys(strands, windowByPane); !maps.Equal(got, want) {
			t.Errorf("overviewWindowKeys() = %v, want %v", got, want)
		}
	})
}

// TestEnsureShellWindow drives the shell window check through its callers, OpenWindow and AttachArgv.
// The check acts only on the window of the recorded console pane.
// It acts only when that window is misnamed or sits before a visible window.
// It also pins the failure episode: a failed repair warns once and sets the episode option,
// and a repair that succeeds with the episode open logs the recovery and unsets the option.
// It captures the process-global logger, so it does not run in parallel.
func TestEnsureShellWindow(t *testing.T) {
	tiergate.Require(t, 0)
	// The fake derives its session pane listing from list-panes, placing every pane in window @0.
	const selvageInSession = "%1"
	tests := []struct {
		name string
		// selvage is the recorded console pane id; empty records none.
		selvage   string
		windows   string
		renameErr error

		wantRename bool
		// wantMoveBehind is the window the console window is moved behind; empty expects no move.
		wantMoveBehind string
		wantWarn       int
		wantInfo       int
		wantSet        bool
		wantUnset      bool
	}{
		{name: "no recorded console pane issues neither", windows: "@0 0 0 0 tmux\n@1 1 0 0 explore\n"},
		{name: "a recorded console pane the session does not carry issues neither", selvage: "%9", windows: "@0 0 0 0 tmux\n@1 1 0 0 explore\n"},
		{name: "a shell window absent from the window listing issues neither", selvage: selvageInSession, windows: "@7 0 0 0 tmux\n"},
		{
			name: "a correct shell after every visible window and before hidden ones issues neither", selvage: selvageInSession,
			windows: "@1 0 0 0 explore\n@0 1 0 0 shell\n@5 2 1 0 batten:other\n",
		},
		{name: "a misnamed shell window is renamed and pinned", selvage: selvageInSession, windows: "@0 0 0 0 tmux\n", wantRename: true},
		{
			name: "a shell window before a visible window is moved behind it", selvage: selvageInSession,
			windows: "@0 0 0 0 shell\n@1 1 0 0 explore\n@5 2 1 0 batten:other\n", wantMoveBehind: "@1",
		},
		{
			name: "a misnamed shell window before a visible window is renamed and moved", selvage: selvageInSession,
			windows: "@0 0 0 0 tmux\n@1 1 0 0 explore\n", wantRename: true, wantMoveBehind: "@1",
		},
		{
			name: "a failed rename logs one Warn and sets the episode option", selvage: selvageInSession, windows: "@0 0 0 0 tmux\n",
			renameErr: errors.New("boom"), wantRename: true, wantWarn: 1, wantSet: true,
		},
		{
			name: "a failed rename with the episode option already set logs no Warn", selvage: selvageInSession, windows: "@0 0 0 1 tmux\n",
			renameErr: errors.New("boom"), wantRename: true,
		},
		{
			name: "a repair that succeeds with the episode open logs the recovery and unsets the option", selvage: selvageInSession,
			windows: "@0 0 0 1 tmux\n", wantRename: true, wantInfo: 1, wantUnset: true,
		},
	}
	for _, tt := range tests {
		for _, via := range []string{"OpenWindow", "AttachArgv"} {
			t.Run(tt.name+"/"+via, func(t *testing.T) {
				buf := logcapture.CaptureVerbose(t)
				e := newTestEngine(t)
				e.executablePath = func() (string, error) { return "/opt/lym/bin/lym", nil }
				if err := SaveState(e.stateDir(), &ReedState{SelvagePaneID: tt.selvage}); err != nil {
					t.Fatalf("SaveState: %v", err)
				}
				fake := installFakeTmux(t, e)
				fake.answer("list-panes", goodAttachListPanes, nil)
				fake.answer("list-windows", tt.windows, nil)
				if tt.renameErr != nil {
					fake.answer("rename-window", "", tt.renameErr)
				}
				fake.answer("-V", fakeVersionOutput, nil)
				fake.answer("list-commands", fakeFullCommandsOutput(), nil)
				fake.answer("display-message", "$0|4321|1700000000", nil)
				fake.answerFormat(windowReadBackFormat, "@9 off\n", nil)
				fake.answer("new-window", "@9\n", nil)

				if via == "OpenWindow" {
					if _, err := e.OpenWindow("batten:one", []string{"300"}); err != nil {
						t.Fatalf("OpenWindow: %v", err)
					}
					// OpenWindow's chained rename-window rides inside its one new-window call, so the verb count below is the check's alone.
				} else {
					e.AttachArgv(80, 24)
				}

				if got := fake.Count("rename-window") > 0; got != tt.wantRename {
					t.Errorf("rename-window issued = %v, want %v: %v", got, tt.wantRename, fake.Sequence())
				}
				pins := 0
				for _, argv := range fake.ArgvFor("set-option") {
					if slices.Contains(argv, "automatic-rename") && slices.Contains(argv, "off") {
						pins++
					}
				}
				if (pins > 0) != (tt.wantRename && tt.renameErr == nil) {
					t.Errorf("automatic-rename pins = %d, want one exactly when the rename succeeds", pins)
				}
				var wantMoves [][]string
				if tt.wantMoveBehind != "" {
					wantMoves = [][]string{{"move-window", "-a", "-s", "@0", "-t", tt.wantMoveBehind}}
				}
				if moves := fake.ArgvFor("move-window"); !slices.EqualFunc(moves, wantMoves, slices.Equal[[]string]) {
					t.Errorf("move-window calls = %v, want %v", moves, wantMoves)
				}
				if got := countLogLines(buf.String(), "WARN", "could not repair the shell window"); got != tt.wantWarn {
					t.Errorf("repair Warn lines = %d, want %d; log:\n%s", got, tt.wantWarn, buf.String())
				}
				if got := countLogLines(buf.String(), "INFO", "the shell window is in place again"); got != tt.wantInfo {
					t.Errorf("recovery Info lines = %d, want %d; log:\n%s", got, tt.wantInfo, buf.String())
				}
				var set, unset bool
				for _, argv := range fake.ArgvFor("set-option") {
					if !strings.Contains(strings.Join(argv, " "), shellCheckFailedOption) {
						continue
					}
					if at := slices.Index(argv, "-t"); at < 0 || at+1 >= len(argv) || argv[at+1] != exactSessionWindowTarget(e.SessionName()) {
						t.Errorf("episode option argv = %v, want -t %s", argv, exactSessionWindowTarget(e.SessionName()))
					}
					if slices.Contains(argv, "-u") {
						unset = true
						continue
					}
					set = true
				}
				if set != tt.wantSet || unset != tt.wantUnset {
					t.Errorf("episode option set = %v, unset = %v, want %v and %v", set, unset, tt.wantSet, tt.wantUnset)
				}
			})
		}
	}
}
