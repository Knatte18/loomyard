// recordings_test.go runs the readers over every recording of KWin and kscreen-doctor.
// It also plans and places windows and runs a retile over the recordings of a desktop at and over its capacity.

package kwinplace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/google/go-cmp/cmp"
)

const recordingsDir = "testdata/recordings"

func readRecording(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(recordingsDir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// journalRunIDs returns the run ids a journal recording holds, in the order they first appear.
func journalRunIDs(journal []byte) []string {
	var ids []string
	for line := range strings.SplitSeq(string(journal), "\n") {
		_, rest, found := strings.Cut(line, scriptLineMarker)
		if !found {
			continue
		}
		id, _, _ := strings.Cut(rest, " ")
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func applyReportOf(t *testing.T, name, runID string) ApplyReport {
	t.Helper()
	lines, ended := ReportLines(readRecording(t, name), runID)
	if !ended {
		t.Fatalf("ReportLines(%s, %s) did not end", name, runID)
	}
	report, err := ParseApplyReport(lines)
	if err != nil {
		t.Fatalf("ParseApplyReport(%s) error = %v", name, err)
	}
	return report
}

// requireTiledUnderPanel asserts the window stays tiled in the zone, which runs below the usable area.
func requireTiledUnderPanel(t *testing.T, report ApplyReport, windowID string, zone int) {
	t.Helper()
	tile := report.Tiles[zone].AbsoluteGeometry
	if tile.Y+tile.Height <= report.Area.Y+report.Area.Height {
		t.Errorf("zone %d ends at %v, not below the usable area %v", zone, tile.Y+tile.Height, report.Area)
	}
	if !slices.Contains(report.Tiles[zone].Windows, windowID) {
		t.Errorf("zone %d holds %q; want %s", zone, report.Tiles[zone].Windows, windowID)
	}
	i := slices.IndexFunc(report.Windows, func(w AppliedWindow) bool { return w.InternalID == windowID })
	if i < 0 {
		t.Fatalf("window %s is not reported", windowID)
	}
	if w := report.Windows[i]; w.Zone != zone || !w.Tiled {
		t.Errorf("window %s zone = %d tiled = %v; want %d tiled", windowID, w.Zone, w.Tiled, zone)
	}
}

// TestRecordings_PlanPassesADesktopOverCapacity plans two placements over recorded states of desktop B3.
// B3 holds more of the hub's windows than its screen's grid takes in both states.
// It holds three tiled and two loose windows in the first, and six windows in the second.
// No window titled as the prime's is shown in either state, so the window starts at B3, the hub's first home.
// The places entries are not recorded.
// Their titles are taken from the recorded captions, and their homes and order keys list the windows homed on B3.
func TestRecordings_PlanPassesADesktopOverCapacity(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		b2 = "d96ae0ca-6369-4493-9eff-ad0f7743711b"
		b3 = "5d6bb87b-8f11-4cb4-b721-297136f4e2c2"
		b4 = "c8e70f97-16dc-4fa1-b81b-e261929eb8f7"
	)
	homedOnB3 := func(worktree string, pid int, title string, key int) Entry {
		return Entry{Worktree: worktree, PID: pid, Title: title, SettledBy: pid, Home: b3, OrderKey: key}
	}
	five := []Entry{
		homedOnB3("fabric-core-pull-replay", 2926639, "T26 [ly:P4] fabric-core-pull-replay", 0),
		homedOnB3("farm-core-connect", 10058, "T6 [ly:P8] farm-core-connect", 1),
		homedOnB3("ahead-await-merge", 3208202, "T13 [ly:P5] ahead-await-merge", 2),
		homedOnB3("tmuxrec-leftover-reedcli-procs", 3223390, "T30 [ly:P0] tmuxrec-leftover-reedcli-procs", 3),
		homedOnB3("batten-corrupt-object-error", 3323195, "T31 [ly:P0] batten-corrupt-object-error", 4),
	}
	six := append(slices.Clone(five),
		homedOnB3("kwinplace-shared-desktop-hubs", 1497621, "T33 [ly:P0] kwinplace-shared-desktop-hubs", 5))

	tests := []struct {
		name     string
		runID    string
		onB3     []Entry
		worktree string
		pid      int
		title    string
		placed   string
	}{
		{
			"FiveWindows", "488818c1ef66", five,
			"kwinplace-shared-desktop-hubs", 1497621, "T33 [ly:P0] kwinplace-shared-desktop-hubs",
			"{f485327c-de7e-4910-b038-470f594f95e0}",
		},
		{
			"SixWindows", "f62ded807de3", six,
			"p0-is-the-hub-beam-value", 1883804, "T1 [ly:P0] p0-is-the-hub-beam-value",
			"{ee5ff5f5-c30d-4407-bd41-fc9bea0860bf}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lines, ended := ReportLines(readRecording(t, "neve-query-over-capacity/journal.txt"), tt.runID)
			if !ended {
				t.Fatalf("ReportLines(%s) did not end", tt.runID)
			}
			snap, err := ParseQueryReport(lines)
			if err != nil {
				t.Fatalf("ParseQueryReport() error = %v", err)
			}
			places := Places{}
			for _, entry := range tt.onB3 {
				places[entry.Worktree] = entry
				if window, open := windowIn(snap, entry.PID, entry.Title); !open || !sitsOn(window, b3, "DP-2") {
					t.Errorf("window of %s on B3 under its title = %+v, %v; want it there", entry.Worktree, window, open)
				}
			}
			if got, want := Capacity(snap.Outputs[0].Geometry, 500, 600), (Grid{Rows: 1, Cols: 4}); got != want {
				t.Errorf("Capacity(%+v) = %+v; want %+v", snap.Outputs[0].Geometry, got, want)
			}
			anchor := StandInAnchor(snap, places, "loomyard", "ORCH [ly:P0] root", func(string) bool { return true })
			if anchor.Desktop != b3 || !anchor.Counted {
				t.Errorf("StandInAnchor() = %+v; want the hub's first home %q, counted", anchor, b3)
			}

			got := Plan(PlanInput{
				Snapshot:       snap,
				Places:         places,
				Mode:           "next",
				MinTileWidth:   500,
				MinTileHeight:  600,
				TilingOutput:   "DP-2",
				Worktree:       tt.worktree,
				PID:            tt.pid,
				Title:          tt.title,
				Anchor:         anchor.Desktop,
				AnchorCounted:  anchor.Counted,
				AnchorFallback: true,
			})

			// Only a person reads the reason, in the placement's log.
			got.Reason = ""
			want := Placement{Target: b4, Placed: tt.placed, Grid: Grid{Rows: 1, Cols: 1}, Zones: []string{tt.placed}, Homeless: true}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("Plan() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRecordings_PlaceFillsTheHubsFirstDesktopWithRoom places a window over a recorded state of desktop B3 with room.
// B3's grid holds three tiled windows and an empty zone, on a screen whose grid takes four.
// The hub remembers the three tiled windows, homed on B3, and B3's two loose windows belong to no hub.
// The parent's window bears a caption its shell has retitled and has no entry, so its place is never known.
// The places entries and the current desktop are not recorded: the operator is taken to view B3.
func TestRecordings_PlaceFillsTheHubsFirstDesktopWithRoom(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		b3     = "5d6bb87b-8f11-4cb4-b721-297136f4e2c2"
		placed = "{f485327c-de7e-4910-b038-470f594f95e0}"
	)
	lines, ended := ReportLines(readRecording(t, "neve-query-over-capacity/journal.txt"), "488818c1ef66")
	if !ended {
		t.Fatal("ReportLines() did not end")
	}
	snap, err := ParseQueryReport(lines)
	if err != nil {
		t.Fatalf("ParseQueryReport() error = %v", err)
	}
	snap.CurrentDesktop = b3

	h := newFlowHarness(t)
	h.req.Worktree, h.req.PID, h.req.Title = "kwinplace-shared-desktop-hubs", 1497621, "T33 [ly:P0] kwinplace-shared-desktop-hubs"
	h.req.Mode, h.req.ParentTitle = "next", "ORCH [ly:P0] root"
	h.req.ModeOf = func(string) (string, error) { return "next", nil }
	for key, window := range []struct {
		worktree string
		pid      int
		title    string
	}{
		{"fabric-core-pull-replay", 2926639, "T26 [ly:P4] fabric-core-pull-replay"},
		{"farm-core-connect", 10058, "T6 [ly:P8] farm-core-connect"},
		{"ahead-await-merge", 3208202, "T13 [ly:P5] ahead-await-merge"},
	} {
		h.seed(Entry{Worktree: window.worktree, PID: window.pid, Title: window.title, SettledBy: window.pid, Home: b3, OrderKey: key, LastDesktop: b3})
	}
	h.flow.ReadTilingOutput = func(context.Context) (string, error) { return "DP-2", nil }
	h.flow.Query = func(context.Context, string, time.Time, time.Duration) (Snapshot, time.Time, error) {
		shown := snap
		shown.Windows = slices.Clone(snap.Windows)
		return shown, h.now, nil
	}

	if err := h.place(); err != nil {
		t.Fatalf("Place() error = %v", err)
	}
	zones := []string{
		"{1253cbe5-5e2b-4a1b-8875-4b1a09a5e549}", "{606ad68b-f214-42e0-8582-c5ea6de119ea}",
		"{1539c39c-befc-48a7-bf63-969018a6d131}", placed,
	}
	h.wantApplies([]ApplyOrder{{TilingOutput: "DP-2", Desktop: b3, Rows: 1, Cols: 4, Zones: zones, Moved: []string{placed}}})
}

// TestRecordings_RetileLeavesNoDesktopOverCapacity retiles a recorded state of desktop B3.
// B3 holds seven of the hub's windows there, on a screen whose grid takes four.
// The places entries are not recorded.
// Their titles are taken from the recorded captions.
// Five of them are homed on B3, and the last two have no home.
func TestRecordings_RetileLeavesNoDesktopOverCapacity(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		b3 = "5d6bb87b-8f11-4cb4-b721-297136f4e2c2"
		b4 = "c8e70f97-16dc-4fa1-b81b-e261929eb8f7"
	)
	lines, ended := ReportLines(readRecording(t, "neve-query-over-capacity/journal.txt"), "fdba7f37b488")
	if !ended {
		t.Fatal("ReportLines() did not end")
	}
	snap, err := ParseQueryReport(lines)
	if err != nil {
		t.Fatalf("ParseQueryReport() error = %v", err)
	}

	h := newFlowHarness(t)
	h.req.MinTileWidth, h.req.MinTileHeight = 500, 600
	for key, window := range []struct {
		worktree string
		pid      int
		title    string
		home     string
	}{
		{"fabric-core-pull-replay", 2926639, "T26 [ly:P4] fabric-core-pull-replay", b3},
		{"farm-core-connect", 10058, "T6 [ly:P8] farm-core-connect", b3},
		{"ahead-await-merge", 3208202, "T13 [ly:P5] ahead-await-merge", b3},
		{"tmuxrec-leftover-reedcli-procs", 3223390, "T30 [ly:P0] tmuxrec-leftover-reedcli-procs", b3},
		{"batten-corrupt-object-error", 3323195, "T31 [ly:P0] batten-corrupt-object-error", b3},
		{"webster-batch-budget-gate-record", 3803180, "T8 [ly:P0] webster-batch-budget-gate-record", ""},
		{"darn-asks-parent-deferred-428132", 3539230, "T32 [ly:P0] darn-asks-parent-deferred-428132", ""},
	} {
		h.seed(Entry{Worktree: window.worktree, PID: window.pid, Title: window.title, SettledBy: window.pid, Home: window.home, OrderKey: key})
	}
	h.flow.ReadTilingOutput = func(context.Context) (string, error) { return "DP-2", nil }
	h.flow.Query = func(context.Context, string, time.Time, time.Duration) (Snapshot, time.Time, error) {
		shown := snap
		shown.Windows = slices.Clone(snap.Windows)
		return shown, h.now, nil
	}
	// zones holds the windows of the last grid built on each desktop.
	zones := map[string][]string{}
	h.report = func(order ApplyOrder) (ApplyReport, error) {
		zones[order.Desktop] = order.Zones
		for i, window := range snap.Windows {
			if slices.Contains(order.Moved, window.InternalID) {
				snap.Windows[i].Desktops = []string{order.Desktop}
			}
		}
		return movedReport(order)
	}

	if _, err := h.retile(nil); err != nil {
		t.Fatalf("Retile() error = %v", err)
	}
	want := map[string][]string{
		b3: {
			"{1253cbe5-5e2b-4a1b-8875-4b1a09a5e549}", "{606ad68b-f214-42e0-8582-c5ea6de119ea}",
			"{1539c39c-befc-48a7-bf63-969018a6d131}", "{009bd3c7-4da5-43cf-a0b5-51c1d1730db8}",
		},
		b4: {
			"{a00b4684-2d2b-40aa-9003-c245cf22a323}", "{a85834a2-64a8-444b-b22b-c95c74189476}",
			"{10c0eee5-1345-4fcc-80d1-f71c63da5deb}",
		},
	}
	if diff := cmp.Diff(want, zones); diff != "" {
		t.Errorf("Retile() zones mismatch (-want +got):\n%s", diff)
	}
}

func TestRecordings_EveryRecordingReads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	entries, err := os.ReadDir(recordingsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		dir := filepath.Join(recordingsDir, entry.Name())
		if journal, err := os.ReadFile(filepath.Join(dir, "journal.txt")); err == nil {
			for _, runID := range journalRunIDs(journal) {
				lines, ended := ReportLines(journal, runID)
				if !ended {
					t.Errorf("%s run %s has no end marker", entry.Name(), runID)
				}
				var err error
				if strings.HasPrefix(entry.Name(), "neve-apply") && !slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, kindCurrent) }) {
					_, err = ParseApplyReport(lines)
				} else {
					_, err = ParseQueryReport(lines)
				}
				if err != nil && !errors.Is(err, ErrNoTilingOutput) {
					t.Errorf("%s run %s: %v", entry.Name(), runID, err)
				}
			}
		}
		if data, err := os.ReadFile(filepath.Join(dir, "kscreen.json")); err == nil {
			if _, err := TilingOutput(data); err != nil {
				t.Errorf("TilingOutput(%s) error = %v", entry.Name(), err)
			}
		}
	}

	t.Run("Query", func(t *testing.T) {
		t.Parallel()
		const runID = "3e269ffe3222"
		const gridDesktop = "5d6bb87b-8f11-4cb4-b721-297136f4e2c2"
		journal := readRecording(t, "neve-query/journal.txt")

		lines, ended := ReportLines(journal, runID)
		if !ended || len(lines) != 38 {
			t.Fatalf("ReportLines() = %d lines, ended %v; want the run's 38 lines, ended", len(lines), ended)
		}
		snapshot, err := ParseQueryReport(lines)
		if err != nil {
			t.Fatalf("ParseQueryReport() error = %v", err)
		}
		if snapshot.CurrentDesktop != "d96ae0ca-6369-4493-9eff-ad0f7743711b" || !snapshot.PerDesktopTiling {
			t.Errorf("current = %q perDesktop = %v", snapshot.CurrentDesktop, snapshot.PerDesktopTiling)
		}
		if len(snapshot.Desktops) != 10 || len(snapshot.Tiles) != len(snapshot.Desktops) {
			t.Errorf("desktops = %d with tiles for %d; want 10 and 10", len(snapshot.Desktops), len(snapshot.Tiles))
		}
		first := snapshot.Tiles[gridDesktop][0]
		want := Rect{X: 2048, Y: 0, Width: 640, Height: 720}
		if first.AbsoluteGeometry != want || first.Padding != 4 || !slices.Equal(first.Windows, []string{"{361307ab-c0d4-43ce-9f90-fcb0f7188820}"}) {
			t.Errorf("first zone = %+v", first)
		}
		if !slices.ContainsFunc(snapshot.Windows, func(w Window) bool { return w.InternalID == "{361307ab-c0d4-43ce-9f90-fcb0f7188820}" }) {
			t.Errorf("snapshot windows lack the window the first zone holds")
		}
		if zone, ok := zoneHolding(snapshot.Tiles[gridDesktop], "{7028d260-eabc-4af0-b043-3833ac29ac27}"); !ok || zone != 1 {
			t.Errorf("zoneHolding() = %d, %v; want 1", zone, ok)
		}

		cut := journal[:strings.Index(string(journal), runID+" end ")]
		if _, ended := ReportLines(cut, runID); ended {
			t.Errorf("ReportLines() of a journal cut before the end marker reads as ended")
		}
	})

	t.Run("NoOutput", func(t *testing.T) {
		t.Parallel()
		lines, _ := ReportLines(readRecording(t, "neve-query-no-output/journal.txt"), "ddb78d6734d7")
		_, err := ParseQueryReport(lines)
		if !errors.Is(err, ErrNoTilingOutput) || !strings.Contains(err.Error(), "NOPE-1") {
			t.Errorf("ParseQueryReport() error = %v; want ErrNoTilingOutput naming NOPE-1", err)
		}
	})

	t.Run("UnknownKindRefused", func(t *testing.T) {
		t.Parallel()
		lines := []string{"bogus {}"}
		if _, err := ParseQueryReport(lines); err == nil || !strings.Contains(err.Error(), `unknown kind "bogus"`) {
			t.Errorf("ParseQueryReport() error = %v; want the unknown kind named", err)
		}
		if _, err := ParseApplyReport(lines); err == nil || !strings.Contains(err.Error(), `unknown kind "bogus"`) {
			t.Errorf("ParseApplyReport() error = %v; want the unknown kind named", err)
		}
	})

	t.Run("Apply", func(t *testing.T) {
		t.Parallel()
		report := applyReportOf(t, "neve-apply/journal.txt", "d5083f4ee1ed")
		if want := (Rect{X: 2048, Y: 0, Width: 2560, Height: 1368}); report.Area != want || len(report.Tiles) != 4 {
			t.Fatalf("area = %v with %d zones; want %v with 4", report.Area, len(report.Tiles), want)
		}
		requireTiledUnderPanel(t, report, "{039c9409-39b2-4563-b6f8-c104f2d75b17}", 2)
	})

	t.Run("ApplyOneRow", func(t *testing.T) {
		t.Parallel()
		report := applyReportOf(t, "neve-apply-one-row/journal.txt", "111ffdc5b886")
		if len(report.Tiles) != 2 {
			t.Fatalf("zones = %d; want 2", len(report.Tiles))
		}
		requireTiledUnderPanel(t, report, "{c4836ac8-556a-4ffb-88df-15c3a01190ff}", 0)
		requireTiledUnderPanel(t, report, "{5c963c1e-af35-47e5-883d-3fa5d0ea8b8f}", 1)
	})

	t.Run("Kscreen", func(t *testing.T) {
		t.Parallel()
		for _, name := range []string{"neve-kscreen/kscreen.json", "neve-kscreen-laptop-off/kscreen.json"} {
			got, err := TilingOutput(readRecording(t, name))
			if err != nil || got != "DP-2" {
				t.Errorf("TilingOutput(%s) = %q, %v; want DP-2", name, got, err)
			}
		}

		var recorded struct {
			Outputs []map[string]any `json:"outputs"`
		}
		if err := json.Unmarshal(readRecording(t, "neve-kscreen/kscreen.json"), &recorded); err != nil {
			t.Fatal(err)
		}
		marshal := func() []byte {
			data, err := json.Marshal(recorded)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		// Reversed, another enabled output comes before the one of the lowest priority.
		slices.Reverse(recorded.Outputs)
		if got, err := TilingOutput(marshal()); err != nil || got != "DP-2" {
			t.Errorf("TilingOutput() of the reversed outputs = %q, %v; want DP-2", got, err)
		}
		recorded.Outputs = slices.DeleteFunc(recorded.Outputs, func(o map[string]any) bool { return o["enabled"] == true })
		if got, err := TilingOutput(marshal()); err == nil {
			t.Errorf("TilingOutput() with no enabled output = %q; want an error", got)
		}
	})
}
