// windoworder_test.go pins the window order's fallback placements and the shell window check.
// It drives OpenWindow and AttachArgv against the scripted multiplexer fake.
// The placements a real tmux decides are pinned by windoworder_integration_test.go.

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

// TestWindowOrder pins the fallback placements of an own window and the overview placement by order key.
// It runs over window listings in the format the session parser reads.
// The relaunch and shell placements are pinned by TestWindowOrder_RealTmux alone.
func TestWindowOrder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		listing  string
		shell    string
		previous string
		// overview selects the overview placement, which reads the listing, the overview windows' keys and the new order.
		overview bool
		keys     map[string]int
		order    int
		want     []string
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			windows := parseSessionWindows(tt.listing)
			if tt.overview {
				if got := overviewWindowInsertArgs(windows, tt.keys, tt.order); !slices.Equal(got, tt.want) {
					t.Errorf("overviewWindowInsertArgs() = %v, want %v", got, tt.want)
				}
				return
			}
			got := ownWindowInsertArgs(windows, tt.shell, tt.previous)
			if !slices.Equal(got, tt.want) {
				t.Errorf("ownWindowInsertArgs() = %v, want %v", got, tt.want)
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
// It covers the answers a real tmux cannot be made to give: a window missing from its own listing and a failing rename.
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
		wantWarn   int
		wantSet    bool
	}{
		{name: "a shell window absent from the window listing issues neither", selvage: selvageInSession, windows: "@7 0 0 0 tmux\n"},
		{
			name: "a failed rename logs one Warn and sets the episode option", selvage: selvageInSession, windows: "@0 0 0 0 tmux\n",
			renameErr: errors.New("boom"), wantRename: true, wantWarn: 1, wantSet: true,
		},
		{
			name: "a failed rename with the episode option already set logs no Warn", selvage: selvageInSession, windows: "@0 0 0 1 tmux\n",
			renameErr: errors.New("boom"), wantRename: true,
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
				moves := fake.ArgvFor("move-window")
				if len(moves) != 0 {
					t.Errorf("move-window calls = %v, want none", moves)
				}
				if got := countLogLines(buf.String(), "WARN", "could not repair the shell window"); got != tt.wantWarn {
					t.Errorf("repair Warn lines = %d, want %d; log:\n%s", got, tt.wantWarn, buf.String())
				}
				var set, unset bool
				for _, argv := range fake.ArgvFor("set-option") {
					if !strings.Contains(strings.Join(argv, " "), shellCheckFailedOption) {
						continue
					}
					if slices.Contains(argv, "-u") {
						unset = true
						continue
					}
					set = true
					if at := slices.Index(argv, "-t"); at < 0 || at+1 >= len(argv) || argv[at+1] != exactSessionWindowTarget(e.SessionName()) {
						t.Errorf("episode option set argv = %v, want -t %s", argv, exactSessionWindowTarget(e.SessionName()))
					}
				}
				if set != tt.wantSet || unset {
					t.Errorf("episode option set = %v, unset = %v, want %v and false", set, unset, tt.wantSet)
				}
			})
		}
	}
}
