// io_test.go tests resolveLivePaneID against fixture ReedState values:
// unknown guid, hidden anchor, empty PaneID, and the happy path.
// SendText, SendKey and CapturePane all resolve their pane through it, so this table pins their shared lookup errors.
// It never calls those three ops, since each makes a real tmux round trip once resolution succeeds.
// The unexported test functions are subtests of the verb-family tests in verbfamilies_test.go.

package reedengine

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestResolveLivePaneID pins the lookup all pane-transport ops share.
func TestResolveLivePaneID(t *testing.T) {
	tiergate.Require(t, 0)
	st := &ReedState{Strands: []Strand{
		{GUID: "live", PaneID: "%1", Display: render.Display{Anchor: render.AnchorOwnWindow}},
		{GUID: "hidden", Display: render.Display{Anchor: render.AnchorHidden}},
		{GUID: "unbound", Display: render.Display{Anchor: render.AnchorOwnWindow}},
	}}

	tests := []struct {
		name       string
		guid       string
		wantPaneID string
		wantErr    bool
	}{
		{"UnknownGuidErrors", "does-not-exist", "", true},
		{"HiddenAnchorErrors", "hidden", "", true},
		{"EmptyPaneIDErrors", "unbound", "", true},
		{"LivePaneResolves", "live", "%1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveLivePaneID(st, tt.guid)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("resolveLivePaneID(%q) = nil error, want error", tt.guid)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveLivePaneID(%q): %v", tt.guid, err)
			}
			if got != tt.wantPaneID {
				t.Errorf("resolveLivePaneID(%q) = %q, want %q", tt.guid, got, tt.wantPaneID)
			}
		})
	}
}

// testCapturePaneArgv pins each capture read's tmux argv.
// It also pins that a capture comes back unchanged, and that a failed capture reaches the caller wrapped.
func testCapturePaneArgv(t *testing.T) {

	const styledScreen = "\x1b[2mTry something\x1b[0m\n"
	tests := []struct {
		name        string
		capture     func(e *Engine) (string, error)
		wantArgv    []string
		answer      string
		captureErr  error
		wantCapture string
	}{
		{
			name:        "plain read",
			capture:     func(e *Engine) (string, error) { return e.CapturePane("a") },
			wantArgv:    []string{"capture-pane", "-p", "-t", "%7"},
			answer:      "plain screen\n",
			wantCapture: "plain screen\n",
		},
		{
			name:        "styled read",
			capture:     func(e *Engine) (string, error) { return e.CapturePaneStyled("a") },
			wantArgv:    []string{"capture-pane", "-e", "-p", "-t", "%7"},
			answer:      styledScreen,
			wantCapture: styledScreen,
		},
		{
			name:       "failed plain read",
			capture:    func(e *Engine) (string, error) { return e.CapturePane("a") },
			wantArgv:   []string{"capture-pane", "-p", "-t", "%7"},
			captureErr: errors.New("can't find pane: %7"),
		},
		{
			name:       "failed styled read",
			capture:    func(e *Engine) (string, error) { return e.CapturePaneStyled("a") },
			wantArgv:   []string{"capture-pane", "-e", "-p", "-t", "%7"},
			captureErr: errors.New("can't find pane: %7"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newTestEngine(t)
			fake := installIfAbsentTmux(t, e, "%7 0 0 100 20 4321\n")
			st := &ReedState{Strands: []Strand{
				{GUID: "a", PaneID: "%7", Display: render.Display{Anchor: render.AnchorOwnWindow}},
			}}
			if err := SaveState(e.stateDir(), st); err != nil {
				t.Fatalf("SaveState: %v", err)
			}
			fake.answer("capture-pane", tt.answer, tt.captureErr)

			got, err := tt.capture(e)

			argv := fake.ArgvFor("capture-pane")
			if len(argv) != 1 || !reflect.DeepEqual(argv[0], tt.wantArgv) {
				t.Errorf("capture-pane argv = %q; want one call %q", argv, tt.wantArgv)
			}
			if tt.captureErr != nil {
				if !errors.Is(err, tt.captureErr) {
					t.Errorf("capture error = %v; want it to wrap %v", err, tt.captureErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("capture: %v", err)
			}
			if got != tt.wantCapture {
				t.Errorf("capture = %q; want %q", got, tt.wantCapture)
			}
		})
	}
}

// TestPasteSubmitArgv pins the exact command list of a paste with and without the trailing Enter.
func TestPasteSubmitArgv(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		submit bool
		want   []string
	}{
		{
			name: "paste with Enter", submit: true,
			want: []string{
				"load-buffer", "-b", "buf", "-",
				";", "paste-buffer", "-p", "-d", "-b", "buf", "-t", "%7",
				";", "send-keys", "-t", "%7", "Enter",
			},
		},
		{
			name: "paste without Enter", submit: false,
			want: []string{
				"load-buffer", "-b", "buf", "-",
				";", "paste-buffer", "-p", "-d", "-b", "buf", "-t", "%7",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pasteSubmitArgv("%7", "buf", tt.submit); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("pasteSubmitArgv = %q; want %q", got, tt.want)
			}
		})
	}
}

// TestActiveClientOnPane pins which client lines count as an active operator.
// It also pins the quiet-window floor of a hand-built Config.
// The floor is tested here, not in config_test.go, which is an external test package and cannot reach operatorQuiet.
func TestActiveClientOnPane(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(1787000100, 0)
	quiet := 5 * time.Second

	tests := []struct {
		name    string
		clients string
		want    bool
	}{
		{"a client on the pane active 1 s ago is active", "%7 1787000099\n", true},
		{"a client on the pane active 6 s ago is not", "%7 1787000094\n", false},
		{"a client on another pane is not", "%8 1787000099\n", false},
		{"an empty list is not", "", false},
		{"a malformed line is skipped", "garbage\n%7 notanumber\n%7 1787000099\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := activeClientOnPane(tt.clients, "%7", now, quiet); got != tt.want {
				t.Errorf("activeClientOnPane(%q) = %v; want %v", tt.clients, got, tt.want)
			}
		})
	}

	for _, seconds := range []int{0, -1} {
		if got := operatorQuiet(Config{OperatorQuietS: seconds}); got != 5*time.Second {
			t.Errorf("operatorQuiet(%d) = %v; want 5s", seconds, got)
		}
	}
	if got := operatorQuiet(Config{OperatorQuietS: 9}); got != 9*time.Second {
		t.Errorf("operatorQuiet(9) = %v; want 9s", got)
	}
}

// testSetWaitMark pins the exact tmux argument lists of a set and a clear, and the unknown-guid refusal.
func testSetWaitMark(t *testing.T) {

	start := time.Unix(1787000000, 0)

	tests := []struct {
		name    string
		guid    string
		label   string
		want    [][]string
		wantErr string
	}{
		{
			name:  "a label sets the label and the start in epoch seconds",
			guid:  "a",
			label: "verify loom",
			want: [][]string{
				{"set-option", "-p", "-t", "%7", "@lym_wait", "verify loom"},
				{"set-option", "-p", "-t", "%7", "@lym_wait_start", "1787000000"},
			},
		},
		{
			name: "an empty label unsets both options",
			guid: "a",
			want: [][]string{
				{"set-option", "-p", "-u", "-t", "%7", "@lym_wait"},
				{"set-option", "-p", "-u", "-t", "%7", "@lym_wait_start"},
			},
		},
		{
			name:    "an unknown guid is an error and sets nothing",
			guid:    "missing",
			label:   "verify loom",
			wantErr: `unknown strand "missing"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEngine(t)
			fake := installIfAbsentTmux(t, e, "%7 0 0 100 20 4321\n")
			st := &ReedState{Strands: []Strand{{GUID: "a", PaneID: "%7", Display: render.Display{Anchor: render.AnchorOwnWindow}}}}
			if err := SaveState(e.stateDir(), st); err != nil {
				t.Fatalf("SaveState: %v", err)
			}

			err := e.SetWaitMark(tt.guid, tt.label, start)
			got := fake.ArgvFor("set-option")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("SetWaitMark error = %v; want it to contain %q", err, tt.wantErr)
				}
				if len(got) != 0 {
					t.Errorf("set-option calls = %v; want none", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("SetWaitMark: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("set-option calls = %v; want %v", got, tt.want)
			}
		})
	}
}
