// windoworder_test.go pins the window order's placements, the shell window's repair and the strands' window choice.
// They run over window listings in the format the session parser reads.
// What a real tmux does with the shell window's rename and move is proven by windowflow_integration_test.go.

package reedengine

import (
	"maps"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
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

// TestPlanShellWindowFix pins how the shell window is repaired and what a repair's outcome does to the failure episode.
func TestPlanShellWindowFix(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	placements := []struct {
		name       string
		windows    []sessionWindow
		wantRename bool
		wantAfter  string
	}{
		{"a shell window named otherwise is renamed", []sessionWindow{{ID: "@0", Name: "tmux"}}, true, ""},
		{"a shell window behind every non-hidden window is not moved", []sessionWindow{{ID: "@1", Name: "explore"}, {ID: "@0", Index: 1, Name: "shell"}}, false, ""},
		{"a non-hidden window after it moves it behind that window", []sessionWindow{{ID: "@0", Name: "shell"}, {ID: "@1", Index: 1, Name: "explore"}}, false, "@1"},
		{"a hidden window after it does not move it", []sessionWindow{{ID: "@0", Name: "shell"}, {ID: "@5", Index: 1, Hidden: true, Name: "batten:one"}}, false, ""},
		{"a shell window the listing lacks plans nothing", []sessionWindow{{ID: "@7", Name: "tmux"}}, false, ""},
		{"an empty listing plans nothing", nil, false, ""},
	}
	for _, tt := range placements {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rename, after := planShellWindowFix(tt.windows, "@0")
			if rename != tt.wantRename || after != tt.wantAfter {
				t.Errorf("planShellWindowFix() = %v, %q; want %v, %q", rename, after, tt.wantRename, tt.wantAfter)
			}
		})
	}

	episodes := []struct {
		name                         string
		failed, episodeOpen, windows bool
		want                         shellEpisode
	}{
		{"success", false, false, false, shellEpisode{}},
		{"success on Windows", false, false, true, shellEpisode{}},
		{"success with the episode open", false, true, false, shellEpisode{Close: true}},
		{"success with the episode open on Windows", false, true, true, shellEpisode{Close: true}},
		{"failure", true, false, false, shellEpisode{Open: true}},
		{"failure on Windows", true, false, true, shellEpisode{Quiet: true}},
		{"failure with the episode open", true, true, false, shellEpisode{Quiet: true}},
		{"failure with the episode open on Windows", true, true, true, shellEpisode{Quiet: true}},
	}
	for _, tt := range episodes {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := planShellEpisode(tt.failed, tt.episodeOpen, tt.windows); got != tt.want {
				t.Errorf("planShellEpisode(%v, %v, %v) = %+v; want %+v", tt.failed, tt.episodeOpen, tt.windows, got, tt.want)
			}
		})
	}
}

// TestStrandsWindowChoice pins both stages of the choice:
// the window of the recorded Selvage pane, then the first window carrying the strands marker.
func TestStrandsWindowChoice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	windowByPane := map[string]string{"%1": "@1", "%2": "@2"}
	recorded := []struct {
		name   string
		state  *ReedState
		want   string
		wantOK bool
	}{
		{"a listed Selvage pane gives its window", &ReedState{SelvagePaneID: "%2"}, "@2", true},
		{"a recorded id the listing lacks finds nothing", &ReedState{SelvagePaneID: "%9"}, "", false},
		{"a nil state finds nothing", nil, "", false},
		{"a state with no Selvage pane finds nothing", &ReedState{}, "", false},
	}
	for _, tt := range recorded {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := shellWindowOf(tt.state, windowByPane)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("shellWindowOf() = %q, %v; want %q, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}

	marked := []struct {
		name    string
		listing string
		want    string
		wantOK  bool
	}{
		{"the first line marked 1 wins", "@0 0\n@1 1\n@2 1\n", "@1", true},
		{"no marked line finds nothing", "@0 0\n@1 0\n", "", false},
		{"a line of the wrong field count is skipped", "@0 1 extra\n1\n@2 1\n", "@2", true},
		{"an empty listing finds nothing", "", "", false},
	}
	for _, tt := range marked {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := markedStrandsWindow(tt.listing)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("markedStrandsWindow(%q) = %q, %v; want %q, %v", tt.listing, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
