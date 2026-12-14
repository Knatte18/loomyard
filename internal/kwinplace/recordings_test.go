// recordings_test.go runs the readers over every recording of KWin and kscreen-doctor.
// It also plans, places and seats windows over the recordings of desktop B3.
// It pins the arm report reader too, which no recording covers.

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

// querySnapshotOf returns the snapshot a recorded query run reports.
func querySnapshotOf(t *testing.T, name, runID string) Snapshot {
	t.Helper()
	lines, ended := ReportLines(readRecording(t, name), runID)
	if !ended {
		t.Fatalf("ReportLines(%s, %s) did not end", name, runID)
	}
	snap, err := ParseQueryReport(lines)
	if err != nil {
		t.Fatalf("ParseQueryReport(%s) error = %v", name, err)
	}
	return snap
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

// The ids of desktop B3 and of its recorded windows, which the recorded query runs of B3 show.
const (
	recordedB3 = "5d6bb87b-8f11-4cb4-b721-297136f4e2c2"
	// recordedLooseFirst, recordedLooseSecond and recordedLooseThird are windows that sit in no tile of B3.
	// In the run fdba7f37b488, each has its frame at the corner of a tile of B3's second row.
	recordedLooseFirst  = "{009bd3c7-4da5-43cf-a0b5-51c1d1730db8}"
	recordedLooseSecond = "{a00b4684-2d2b-40aa-9003-c245cf22a323}"
	recordedLooseThird  = "{10c0eee5-1345-4fcc-80d1-f71c63da5deb}"
	// recordedPlaced is the window of the worktree kwinplace-shared-desktop-hubs, the one the tests place.
	recordedPlaced = "{f485327c-de7e-4910-b038-470f594f95e0}"
)

// TestRecordings_PlanTakesTheFirstFreeTileOfARecordedDesktop plans a placement over three recorded states of desktop B3.
// The tiling stands as the operator set it: four tiles with the last free, then eight and ten with the first row held.
// A window that sits in no tile takes up the tile it covers, unless it is the placed window itself.
// Of eight tiles, one such window covers the first of the second row, and the placed window covers the next.
func TestRecordings_PlanTakesTheFirstFreeTileOfARecordedDesktop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		runID string
		tile  int
	}{
		{"TheLastOfFourTilesIsFree", "488818c1ef66", 3},
		{"TheTileThePlacedWindowCoversIsFree", "f62ded807de3", 5},
		{"TheLastTileOfTheFirstRowOfTenIsFree", "fdba7f37b488", 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			snap := querySnapshotOf(t, "neve-query-over-capacity/journal.txt", tt.runID)

			got := Plan(PlanInput{
				Snapshot:     snap,
				Places:       Places{},
				Mode:         "same",
				TilingOutput: "DP-2",
				Worktree:     "kwinplace-shared-desktop-hubs",
				Window:       recordedPlaced,
				Anchor:       recordedB3,
			})

			// Only a person reads the reason, in the placement's log.
			got.Reason = ""
			if diff := cmp.Diff(Placement{Target: recordedB3, Tile: tt.tile}, got); diff != "" {
				t.Errorf("Plan() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRecordings_PlaceCountsFromTheRetitledOrchWindow places a window over a recorded state.
// The parent orch's window sits on B2 under a caption its shell has retitled, and is found from its tmux client.
// B3, the desktop after it, has a tiling of three tiled windows and a free tile.
// The hub remembers the three tiled windows, homed on B3, and B3's two loose windows belong to no hub.
// The places entries, the client's process chain and the current desktop are not recorded:
// the operator is taken to view B0.
func TestRecordings_PlaceCountsFromTheRetitledOrchWindow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		// orchTerminal is the recorded process of the window captioned "loomyard : tmux: client — Konsole".
		orchTerminal = 3500502
		orchClient   = 3500600
		recordedB0   = "df845716-4ee2-4cf3-882d-1052b45e85c8"
	)
	snap := querySnapshotOf(t, "neve-query-over-capacity/journal.txt", "488818c1ef66")
	snap.CurrentDesktop = recordedB0

	h := newFlowHarness(t)
	h.req.Worktree, h.req.PID, h.req.Title = "kwinplace-shared-desktop-hubs", 1497621, "T33 [ly:P0] kwinplace-shared-desktop-hubs"
	h.req.Mode = "next"
	h.clients, h.parents = []int{orchClient}, map[int]int{orchClient: orchTerminal}
	for key, window := range []struct {
		worktree string
		pid      int
		title    string
	}{
		{"fabric-core-pull-replay", 2926639, "T26 [ly:P4] fabric-core-pull-replay"},
		{"farm-core-connect", 10058, "T6 [ly:P8] farm-core-connect"},
		{"ahead-await-merge", 3208202, "T13 [ly:P5] ahead-await-merge"},
	} {
		h.seed(Entry{Worktree: window.worktree, PID: window.pid, Title: window.title, SettledBy: window.pid, Home: recordedB3, OrderKey: key, LastDesktop: recordedB3})
	}
	h.flow.ReadTilingOutput = func(context.Context) (string, error) { return "DP-2", nil }
	h.flow.Query = func(context.Context, string, time.Time, time.Duration) (Snapshot, time.Time, error) {
		shown := snap
		shown.Windows = slices.Clone(snap.Windows)
		return shown, h.now, nil
	}
	h.report = func(order ApplyOrder) (ApplyReport, error) { return appliedReport(order), nil }

	if err := h.place(); err != nil {
		t.Fatalf("Place() error = %v", err)
	}
	h.wantApplies([]ApplyOrder{{TilingOutput: "DP-2", Desktop: recordedB3, Moved: []string{recordedPlaced}, Snaps: []Snap{{recordedPlaced, 3}}}})
}

// TestRecordings_SeatPutsTheLooseWindowsOfARecordedDesktopIntoItsFreeTiles seats the windows of a recorded state of B3.
// B3 holds ten tiles, four of them held in the first row, and three windows of the hub that sit in no tile.
// The places entries are not recorded.
// Their titles are taken from the recorded captions.
func TestRecordings_SeatPutsTheLooseWindowsOfARecordedDesktopIntoItsFreeTiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	snap := querySnapshotOf(t, "neve-query-over-capacity/journal.txt", "fdba7f37b488")

	h := newFlowHarness(t)
	for key, window := range []struct {
		worktree string
		pid      int
		title    string
	}{
		{"fabric-core-pull-replay", 2926639, "T26 [ly:P4] fabric-core-pull-replay"},
		{"farm-core-connect", 10058, "T6 [ly:P8] farm-core-connect"},
		{"ahead-await-merge", 3208202, "T13 [ly:P5] ahead-await-merge"},
		{"webster-batch-budget-gate-record", 3803180, "T8 [ly:P0] webster-batch-budget-gate-record"},
		{"tmuxrec-leftover-reedcli-procs", 3223390, "T30 [ly:P0] tmuxrec-leftover-reedcli-procs"},
		{"batten-corrupt-object-error", 3323195, "T31 [ly:P0] batten-corrupt-object-error"},
		{"darn-asks-parent-deferred-428132", 3539230, "T32 [ly:P0] darn-asks-parent-deferred-428132"},
	} {
		h.seed(Entry{Worktree: window.worktree, PID: window.pid, Title: window.title, SettledBy: window.pid, Home: recordedB3, OrderKey: key})
	}
	h.flow.ReadTilingOutput = func(context.Context) (string, error) { return "DP-2", nil }
	h.flow.Query = func(context.Context, string, time.Time, time.Duration) (Snapshot, time.Time, error) {
		shown := snap
		shown.Windows = slices.Clone(snap.Windows)
		return shown, h.now, nil
	}
	h.report = func(order ApplyOrder) (ApplyReport, error) { return appliedReport(order), nil }

	h.seat(nil)
	// The loose windows keep the order of the tiles their frames start at, and the free tiles begin at the fifth.
	h.wantApplies([]ApplyOrder{{
		TilingOutput: "DP-2",
		Desktop:      recordedB3,
		Moved:        []string{},
		Snaps:        []Snap{{recordedLooseFirst, 4}, {recordedLooseSecond, 5}, {recordedLooseThird, 6}},
	}})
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
		const tiledDesktop = "5d6bb87b-8f11-4cb4-b721-297136f4e2c2"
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
		first := snapshot.Tiles[tiledDesktop][0]
		want := Rect{X: 2048, Y: 0, Width: 640, Height: 720}
		if first.AbsoluteGeometry != want || first.Padding != 4 || !slices.Equal(first.Windows, []string{"{361307ab-c0d4-43ce-9f90-fcb0f7188820}"}) {
			t.Errorf("first zone = %+v", first)
		}
		if !slices.ContainsFunc(snapshot.Windows, func(w Window) bool { return w.InternalID == "{361307ab-c0d4-43ce-9f90-fcb0f7188820}" }) {
			t.Errorf("snapshot windows lack the window the first zone holds")
		}
		if zone, ok := zoneHolding(snapshot.Tiles[tiledDesktop], "{7028d260-eabc-4af0-b043-3833ac29ac27}"); !ok || zone != 1 {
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

func TestParseArmReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		lines []string
		// want is what the error holds, "" for a report of a script that waits.
		want string
		// wantIs is an error the returned one wraps, nil for none.
		wantIs error
	}{
		{name: "TheScriptWaits", lines: []string{`armed {"desktop":"d2"}`, `end {}`}},
		{name: "ADesktopKWinDoesNotHave", lines: []string{`no-desktop {"desktop":"gone"}`, `end {}`}, want: `no desktop "gone"`},
		{name: "AnOutputKWinDoesNotHave", lines: []string{`no-output {"output":"NOPE-1"}`, `end {}`}, want: "NOPE-1", wantIs: ErrNoTilingOutput},
		{name: "NothingAboutTheWindow", lines: []string{`end {}`}, want: "says nothing of the window"},
		{name: "ALineOfAnotherKind", lines: []string{`window {}`, `end {}`}, want: `unknown kind "window"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := ParseArmReport(tt.lines)
			if tt.want == "" {
				if err != nil {
					t.Errorf("ParseArmReport() = %v; want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ParseArmReport() = %v; want an error holding %q", err, tt.want)
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("ParseArmReport() = %v; want it to wrap %v", err, tt.wantIs)
			}
		})
	}
}
