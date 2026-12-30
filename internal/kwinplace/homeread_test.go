// homeread_test.go pins which moved windows a read of the hub's windows homes anew, over hand-built snapshots.
// It also pins which windows then go back to their freed homes.

package kwinplace

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/google/go-cmp/cmp"
)

func TestFlow_RecordMovedHomesThenReturnToFreedHomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The walk up a client's ancestors stops before process 1, so the window's process takes another id.
	const windowPID = 9
	movable := func(desktops ...string) Window {
		window := planWindow(1, desktops...)
		window.PID = windowPID
		return window
	}

	tests := []struct {
		name  string
		setup func(h *flowHarness, entry *Entry)
		// clients answers the session's terminal clients of t1;
		// nil means process 950.
		clients func(h *flowHarness) ([]int, error)
		// mode answers each worktree's mode;
		// nil means same.
		mode     func(string) (string, error)
		wantHome string
		// wantPID and wantLast are the saved entry's window process and last desktop, unchecked when zero.
		wantPID  int
		wantLast string
		want     []RehomedWindow
		// wantReturned and wantApplies are the windows that went back to their homes, and the applies that took them.
		wantReturned []RetiledWindow
		wantApplies  []ApplyOrder
		wantAwaits   bool
	}{
		{
			name: "AWindowInATileOfAnotherDesktopIsHomedThere",
			setup: func(h *flowHarness, _ *Entry) {
				h.windows = append(h.windows, planWindow(3, "d3"))
				h.tiles["d3"] = tilesHolding("w1", "w3", "")
				h.seed(homed(3, "d3", 1))
			},
			wantHome: "d3",
			want:     []RehomedWindow{{Worktree: "t1", Desktop: "B2"}},
		},
		{
			name:     "AWindowStandingWhereItWasLastPutKeepsItsHome",
			setup:    func(_ *flowHarness, entry *Entry) { entry.LastDesktop = "d3" },
			wantHome: "d2",
		},
		{
			name: "AWindowSeenBackOnItsHomeIsRecordedThere",
			setup: func(h *flowHarness, entry *Entry) {
				entry.LastDesktop = "d3"
				h.windows = []Window{movable("d2")}
			},
			wantHome: "d2",
			wantLast: "d2",
		},
		{
			name: "TheEntrysOwnWindowDecidesOverAnEarlierClient",
			setup: func(h *flowHarness, _ *Entry) {
				h.windows = append(h.windows, planWindow(8, "d1"))
				h.tiles["d1"] = tilesHolding("w8", "", "")
				h.parents[960] = 8
			},
			clients:  func(*flowHarness) ([]int, error) { return []int{960, 950}, nil },
			wantHome: "d3",
			want:     []RehomedWindow{{Worktree: "t1", Desktop: "B2"}},
		},
		{
			name: "AnotherTerminalBesideTheEntrysOpenWindowKeepsItsHome",
			setup: func(h *flowHarness, _ *Entry) {
				h.windows = append(h.windows, planWindow(8, "d1"))
				h.tiles["d1"] = tilesHolding("w8", "", "")
				h.parents[960] = 8
			},
			clients:  func(*flowHarness) ([]int, error) { return []int{960}, nil },
			wantHome: "d2",
		},
		{
			name: "AnEntryThatTookANewerWindowDuringTheReadIsLeftAlone",
			clients: func(h *flowHarness) ([]int, error) {
				// The newer window is settled too, so only its process id tells it apart.
				return []int{950}, errors.Join(RecordOpen(h.path, "t1", 77, "T77!", h.now), Settle(h.path, "t1", 77, "", h.now))
			},
			wantHome: "d2",
			wantPID:  77,
		},
		{
			name:     "AWindowWithNoHomeIsHomedWhereItIsTiled",
			setup:    func(_ *flowHarness, entry *Entry) { entry.Home = "" },
			wantHome: "d3",
			want:     []RehomedWindow{{Worktree: "t1", Desktop: "B2"}},
		},
		{
			name: "AWindowInATileOfItsHomeKeepsIt",
			setup: func(h *flowHarness, _ *Entry) {
				h.windows = []Window{movable("d2")}
				h.tiles["d2"] = tilesHolding("w1", "", "")
			},
			wantHome: "d2",
		},
		{
			name:     "AnUntiledWindowKeepsItsHome",
			setup:    func(h *flowHarness, _ *Entry) { h.tiles["d3"] = tilesHolding("", "", "") },
			wantHome: "d2",
		},
		{
			name:     "AWindowOnEveryDesktopKeepsItsHome",
			setup:    func(h *flowHarness, _ *Entry) { h.windows = []Window{movable("d1", "d2", "d3")} },
			wantHome: "d2",
		},
		{
			name:     "AMinimizedWindowKeepsItsHome",
			setup:    func(h *flowHarness, _ *Entry) { h.windows[0].Minimized = true },
			wantHome: "d2",
		},
		{
			name:     "AWindowOnAnotherScreenKeepsItsHome",
			setup:    func(h *flowHarness, _ *Entry) { h.windows[0].Output = "HDMI" },
			wantHome: "d2",
		},
		{
			name:     "AWindowWhosePlacementRunsKeepsItsHome",
			setup:    func(_ *flowHarness, entry *Entry) { entry.SettledBy = 0 },
			wantHome: "d2",
		},
		{
			name:     "AWorktreeWhoseModeIsOffKeepsItsHome",
			mode:     offFor("t1"),
			wantHome: "d2",
		},
		{
			name: "AModeThatDoesNotReadKeepsItsHome",
			mode: func(worktree string) (string, error) {
				if worktree == "t1" {
					return "", errors.New("mode unreadable")
				}
				return "same", nil
			},
			wantHome: "d2",
		},
		{
			name:     "ASessionWithNoClientKeepsItsHome",
			clients:  func(*flowHarness) ([]int, error) { return nil, nil },
			wantHome: "d2",
		},
		{
			name:     "ASessionWhoseClientsAreNotListedKeepsItsHome",
			clients:  func(*flowHarness) ([]int, error) { return nil, errors.New("tmux broke") },
			wantHome: "d2",
		},
		{
			name: "AClientWhoseProcessShowsSeveralWindowsKeepsItsHome",
			setup: func(h *flowHarness, entry *Entry) {
				// Neither window reads as the entry's own.
				entry.Title = "closed"
				second := movable("d1")
				second.InternalID = "w1b"
				h.windows = append(h.windows, second)
			},
			wantHome: "d2",
		},
		{
			name: "AWindowItsFullHomePassedOnGoesBackIntoAFreeTile",
			setup: func(h *flowHarness, entry *Entry) {
				entry.LastDesktop, entry.AwaitsHome = "d3", true
				h.windows = append(h.windows, planWindow(5, "d2"))
				h.tiles["d2"] = tilesHolding("w5", "", "")
			},
			wantHome:     "d2",
			wantLast:     "d2",
			wantReturned: []RetiledWindow{{"t1", "B1"}},
			wantApplies:  []ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{"w1", 1}}, KeepActive: true}},
		},
		{
			name: "AWindowAwaitingAHomeThatIsStillFullStays",
			setup: func(h *flowHarness, entry *Entry) {
				entry.LastDesktop, entry.AwaitsHome = "d3", true
				h.windows = append(h.windows, planWindow(5, "d2"))
				h.tiles["d2"] = tilesHolding("w5")
			},
			wantHome:   "d2",
			wantLast:   "d3",
			wantAwaits: true,
		},
		{
			name:     "AnAwaitingWindowMovedByHandIsHomedWhereItStands",
			setup:    func(_ *flowHarness, entry *Entry) { entry.LastDesktop, entry.AwaitsHome = "d1", true },
			wantHome: "d3",
			want:     []RehomedWindow{{Worktree: "t1", Desktop: "B2"}},
		},
		{
			name: "AnAwaitingWindowMovedByHandIntoNoTileStays",
			setup: func(h *flowHarness, entry *Entry) {
				entry.LastDesktop, entry.AwaitsHome = "d1", true
				h.tiles["d3"] = tilesHolding("", "", "")
			},
			wantHome:   "d2",
			wantLast:   "d1",
			wantAwaits: true,
		},
		{
			name: "AnAwaitingMinimizedWindowStays",
			setup: func(h *flowHarness, entry *Entry) {
				entry.LastDesktop, entry.AwaitsHome = "d3", true
				h.windows[0].Minimized = true
			},
			wantHome:   "d2",
			wantAwaits: true,
		},
		{
			name:       "AnAwaitingWindowWhoseModeIsOffStays",
			setup:      func(_ *flowHarness, entry *Entry) { entry.LastDesktop, entry.AwaitsHome = "d3", true },
			mode:       offFor("t1"),
			wantHome:   "d2",
			wantAwaits: true,
		},
		{
			name: "AWindowKWinLeftWhereItWasStillAwaitsItsHome",
			setup: func(h *flowHarness, entry *Entry) {
				entry.LastDesktop, entry.AwaitsHome = "d3", true
				h.report = func(ApplyOrder) (ApplyReport, error) {
					return ApplyReport{Windows: []AppliedWindow{{InternalID: "w1", Desktops: []string{"d3"}, Output: "DP"}}}, nil
				}
			},
			wantHome:    "d2",
			wantLast:    "d3",
			wantApplies: []ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{"w1", 0}}, KeepActive: true}},
			wantAwaits:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newFlowHarness(t)
			h.windows = []Window{movable("d3")}
			h.parents[950] = windowPID
			h.tiles["d3"] = tilesHolding("w1", "", "")
			entry := homed(1, "d2", 0)
			entry.PID, entry.SettledBy = windowPID, windowPID
			if tt.setup != nil {
				tt.setup(h, &entry)
			}
			h.seed(entry)
			// Window 2 is closed; its entry holds key 0 of d3.
			h.seed(homed(2, "d3", 0))
			clients := tt.clients
			if clients == nil {
				clients = func(*flowHarness) ([]int, error) { return []int{950}, nil }
			}
			mode := tt.mode
			if mode == nil {
				mode = func(string) (string, error) { return "same", nil }
			}

			got, _, err := h.flow.RecordMovedHomes(context.Background(), HomeReadRequest{
				BoltDir: h.req.BoltDir,
				Mode:    mode,
				Clients: func(worktree string) ([]int, error) {
					if worktree != "t1" {
						return nil, nil
					}
					return clients(h)
				},
			})
			if err != nil {
				t.Fatalf("RecordMovedHomes() error = %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("RecordMovedHomes() mismatch (-want +got):\n%s", diff)
			}
			if len(h.applies) != 0 {
				t.Errorf("applies of the read = %v; want none", h.applies)
			}
			returned, err := h.flow.ReturnToFreedHomes(context.Background(), h.retileRequest(mode))
			if err != nil {
				t.Fatalf("ReturnToFreedHomes() error = %v", err)
			}
			if !slices.Equal(returned, tt.wantReturned) {
				t.Errorf("ReturnToFreedHomes() = %v; want %v", returned, tt.wantReturned)
			}
			h.wantApplies(tt.wantApplies)
			saved := ReadPlaces(h.path)["t1"]
			if saved.AwaitsHome != tt.wantAwaits {
				t.Errorf("t1 awaits its home = %v; want %v", saved.AwaitsHome, tt.wantAwaits)
			}
			if saved.Home != tt.wantHome {
				t.Errorf("home of t1 = %q; want %q", saved.Home, tt.wantHome)
			}
			if tt.wantPID != 0 && saved.PID != tt.wantPID {
				t.Errorf("window process of t1 = %d; want %d", saved.PID, tt.wantPID)
			}
			if tt.wantLast != "" && saved.LastDesktop != tt.wantLast {
				t.Errorf("last desktop of t1 = %q; want %q", saved.LastDesktop, tt.wantLast)
			}
			if tt.want == nil {
				return
			}
			want := entry
			want.Home, want.HomeName, want.HomeNumber, want.OrderKey, want.LastDesktop, want.Output, want.AwaitsHome = "d3", "B2", 3, 1, "d3", "DP", false
			if diff := cmp.Diff(want, saved); diff != "" {
				t.Errorf("entry of t1 mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
