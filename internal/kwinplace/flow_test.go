// flow_test.go pins the placement flow's waits, lock, records and command over hand-built snapshots and a fake clock.

package kwinplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/google/go-cmp/cmp"
)

// TestFlow_PlaceLogsWhyItGaveUpOnTheParent is not parallel: it captures the process-wide logger.
func TestFlow_PlaceLogsWhyItGaveUpOnTheParent(t *testing.T) {
	tiergate.Require(t, 0)

	tests := []struct {
		name string
		// parent seeds the parent's entry, nil for none.
		parent func(h *flowHarness)
		want   string
	}{
		{"NoParentEntry", nil, `the places file holds no entry of \"t9\" at least 10s after the wait began`},
		{"AnUnsettledParent", func(h *flowHarness) { h.reopen(parentName, 9) }, `the placement of the window of \"t9\" did not finish within 3m0s`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.CaptureVerbose(t)
			h := newFlowHarness(t)
			if tt.parent != nil {
				tt.parent(h)
			}
			if err := h.place(); err != nil {
				t.Fatalf("Place() error = %v", err)
			}
			got := logs.String()
			for _, line := range []string{"kwinplace: waiting for the parent window's place", "kwinplace: gave up waiting for the parent window's place", tt.want} {
				if !strings.Contains(got, line) {
					t.Errorf("logs = %q; want them to hold %q", got, line)
				}
			}
		})
	}

	t.Run("ACancelLogsNoGiveUp", func(t *testing.T) {
		logs := logcapture.CaptureVerbose(t)
		h := newFlowHarness(t)
		h.reopen(parentName, 9)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h.onSleep = func(int) { cancel() }
		if err := h.flow.Place(ctx, h.req); !errors.Is(err, context.Canceled) {
			t.Fatalf("Place() error = %v; want context.Canceled", err)
		}
		if got, line := logs.String(), "kwinplace: gave up waiting for the parent window's place"; strings.Contains(got, line) {
			t.Errorf("logs = %q; want them not to hold %q", got, line)
		}
	})
}

func TestMode(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		perTask, machine, want string
	}{
		{"", "same", "same"},
		{"next", "off", "next"},
		{"off", "same", "off"},
	}
	for _, tt := range tests {
		if got := Mode(tt.perTask, tt.machine); got != tt.want {
			t.Errorf("Mode(%q, %q) = %q; want %q", tt.perTask, tt.machine, got, tt.want)
		}
	}
}

// parentName is the worktree the placed window of a harness is placed from.
const parentName = "t9"

type queryCall struct {
	at     time.Time
	after  time.Time
	within time.Duration
}

// armCall is what the flow told its arm call.
type armCall struct {
	tilingOutput string
	desktop      string
	title        string
	within       time.Duration
}

// flowHarness drives one flow over a fake clock that only its sleeps, queries and lock acquires move.
// The placed window is number 1 of worktree t1, and windows lists what every query reports.
// Every desktop holds three free tiles to begin with, and an apply puts the windows it moves and snaps there.
type flowHarness struct {
	t     *testing.T
	flow  Flow
	req   Request
	path  string
	start time.Time
	now   time.Time

	windows  []Window
	desktops []Desktop
	current  string
	tiles    map[string][]Tile
	tiled    bool
	// worktrees is what the request's worktree list answers.
	worktrees []string
	// afterErr is what the after-place call returns.
	afterErr error
	// The arm call answers armPlugin, or armErr with no plugin when armErr is set.
	armPlugin string
	armErr    error
	// disarmErr is what the disarm call answers.
	disarmErr error

	queryTakes time.Duration
	// onQuery runs before the query numbered n, from 1, is answered.
	onQuery func(n int)
	// onSleep runs after the sleep numbered n, from 1.
	onSleep func(n int)
	// report answers an apply instead of the harness; its error fails it.
	report  func(order ApplyOrder) (ApplyReport, error)
	onAfter func(ctx context.Context)

	events  []string
	queries []queryCall
	sleeps  []time.Duration
	applies []ApplyOrder
	afters  []context.Context
	arms    []armCall
	disarms []string
}

func newFlowHarness(t *testing.T) *flowHarness {
	t.Helper()
	boltDir := t.TempDir()
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	h := &flowHarness{
		t:        t,
		path:     PlacesPath(boltDir),
		start:    start,
		now:      start,
		windows:  []Window{planWindow(1, "d3")},
		desktops: []Desktop{{ID: "d1", Name: "B0", Order: 0}, {ID: "d2", Name: "B1", Order: 1}, {ID: "d3", Name: "B2", Order: 2}},
		current:  "d1",
		tiles:    map[string][]Tile{"d1": tilesHolding("", "", ""), "d2": tilesHolding("", "", ""), "d3": tilesHolding("", "", "")},
		tiled:    true,

		armPlugin: "lym-kwinplace-armed",
		worktrees: []string{"t1", "t2", "t3", "t4", parentName},
		req: Request{
			BoltDir:  boltDir,
			Worktree: "t1",
			Title:    "T1!",
			PID:      1,
			Parent:   parentName,
			Mode:     "same",
			ModeOf:   offFor(),
		},
	}
	h.req.Worktrees = func() ([]string, error) { return h.worktrees, nil }
	h.flow = Flow{
		Query: func(_ context.Context, _ string, after time.Time, within time.Duration) (Snapshot, time.Time, error) {
			h.events = append(h.events, "query")
			h.queries = append(h.queries, queryCall{at: h.now, after: after, within: within})
			if h.onQuery != nil {
				h.onQuery(len(h.queries))
			}
			h.now = h.now.Add(h.queryTakes)
			return Snapshot{
				CurrentDesktop:   h.current,
				Desktops:         h.desktops,
				Outputs:          []Output{{Name: "DP", Geometry: Rect{Width: 1536, Height: 960}}},
				PerDesktopTiling: h.tiled,
				Windows:          slices.Clone(h.windows),
				Tiles:            h.tiles,
			}, h.now, nil
		},
		Apply: func(_ context.Context, order ApplyOrder) (ApplyReport, error) {
			h.events = append(h.events, "apply")
			h.applies = append(h.applies, order)
			if h.report != nil {
				return h.report(order)
			}
			return h.apply(order)
		},
		Arm: func(_ context.Context, tilingOutput, desktop, title string, within time.Duration) (string, error) {
			h.events = append(h.events, "arm")
			h.arms = append(h.arms, armCall{tilingOutput: tilingOutput, desktop: desktop, title: title, within: within})
			if h.armErr != nil {
				return "", h.armErr
			}
			return h.armPlugin, nil
		},
		Disarm: func(_ context.Context, plugin string) error {
			h.events = append(h.events, "disarm "+plugin)
			h.disarms = append(h.disarms, plugin)
			return h.disarmErr
		},
		ReadTilingOutput: func(context.Context) (string, error) { return "DP", nil },
		afterPlace: func(ctx context.Context) error {
			h.events = append(h.events, "after")
			h.afters = append(h.afters, ctx)
			if h.onAfter != nil {
				h.onAfter(ctx)
			}
			return h.afterErr
		},
		now: func() time.Time { return h.now },
		sleep: func(_ context.Context, d time.Duration) {
			h.sleeps = append(h.sleeps, d)
			h.now = h.now.Add(d)
			if h.onSleep != nil {
				h.onSleep(len(h.sleeps))
			}
		},
		lockPath:         filepath.Join(t.TempDir(), placementLockFileName),
		acquireLock:      lock.AcquireWriteLock,
		windowWait:       defaultWindowWait,
		parentWait:       defaultParentWait,
		parentAbsentWait: defaultParentAbsentWait,
		lockWait:         defaultLockWait,
		placeAttempts:    defaultPlaceAttempts,
		retryPause:       defaultRetryPause,
	}
	return h
}

// appliedReport answers an apply with every window it moved or snapped on the order's desktop.
func appliedReport(order ApplyOrder) ApplyReport {
	var report ApplyReport
	ids := slices.Clone(order.Moved)
	for _, snap := range order.Snaps {
		if !slices.Contains(ids, snap.Window) {
			ids = append(ids, snap.Window)
		}
	}
	for _, id := range ids {
		report.Windows = append(report.Windows, AppliedWindow{InternalID: id, Desktops: []string{order.Desktop}})
	}
	return report
}

// land puts the order's moved windows on its desktop and each snapped window in its tile, as later queries show them.
func (h *flowHarness) land(order ApplyOrder) {
	leaving := map[string]bool{}
	for _, id := range order.Moved {
		leaving[id] = true
	}
	for _, snap := range order.Snaps {
		leaving[snap.Window] = true
	}
	tiles := map[string][]Tile{}
	for desktop, list := range h.tiles {
		tiles[desktop] = slices.Clone(list)
		for i, tile := range tiles[desktop] {
			tiles[desktop][i].Windows = slices.DeleteFunc(slices.Clone(tile.Windows), func(id string) bool { return leaving[id] })
		}
	}
	for _, snap := range order.Snaps {
		tile := &tiles[order.Desktop][snap.Tile]
		tile.Windows = append(tile.Windows, snap.Window)
	}
	h.tiles = tiles
	for i, window := range h.windows {
		if slices.Contains(order.Moved, window.InternalID) {
			h.windows[i].Desktops, h.windows[i].Output = []string{order.Desktop}, order.TilingOutput
		}
	}
}

// apply lands the order and answers it with the windows it put there and the desktop's tiles as they now stand.
func (h *flowHarness) apply(order ApplyOrder) (ApplyReport, error) {
	h.land(order)
	report := appliedReport(order)
	report.Tiles = slices.Clone(h.tiles[order.Desktop])
	return report, nil
}

// seed writes one entry to the places file.
func (h *flowHarness) seed(entry Entry) {
	h.t.Helper()
	if err := writePlaces(h.path, func(places Places) Places {
		places[entry.Worktree] = entry
		return places
	}); err != nil {
		h.t.Fatal(err)
	}
}

// parentOn records the parent's window as placed on desktop.
func (h *flowHarness) parentOn(desktop string) {
	h.seed(Entry{Worktree: parentName, PID: 9, Title: "T9!", SettledBy: 9, LastDesktop: desktop})
}

// reopen records a new window of worktree, which leaves its entry unsettled.
func (h *flowHarness) reopen(worktree string, pid int) {
	h.t.Helper()
	if err := RecordOpen(h.path, worktree, pid, "T!", h.now); err != nil {
		h.t.Fatal(err)
	}
}

func (h *flowHarness) place() error {
	return h.flow.Place(context.Background(), h.req)
}

// wantEnded checks that the flow settled the window's entry, applied applies times and ran its command commands times.
func (h *flowHarness) wantEnded(applies, commands int) {
	h.t.Helper()
	if entry := ReadPlaces(h.path)["t1"]; !entry.Settled() {
		h.t.Errorf("entry = %+v; want it settled", entry)
	}
	if len(h.applies) != applies || len(h.afters) != commands {
		h.t.Errorf("applies, after-place calls = %d, %d; want %d, %d", len(h.applies), len(h.afters), applies, commands)
	}
}

// wantApplies checks that the flow ran the applies want names, in order.
func (h *flowHarness) wantApplies(want []ApplyOrder) {
	h.t.Helper()
	if diff := cmp.Diff(want, h.applies); diff != "" {
		h.t.Errorf("applies mismatch (-want +got):\n%s", diff)
	}
}

func (h *flowHarness) wantTarget(desktop string) {
	h.t.Helper()
	if len(h.applies) != 1 || h.applies[0].Desktop != desktop {
		h.t.Errorf("applies = %+v; want one on %q", h.applies, desktop)
	}
}

// seedSitting records window n as settled on desktop d2, its home, under order key key.
func (h *flowHarness) seedSitting(n, key int) {
	h.t.Helper()
	entry := homed(n, "d2", key)
	entry.LastDesktop = "d2"
	h.seed(entry)
}

// wantKeys checks the order key of each named worktree.
func (h *flowHarness) wantKeys(want map[string]int) {
	h.t.Helper()
	places := ReadPlaces(h.path)
	for worktree, key := range want {
		if got := places[worktree].OrderKey; got != key {
			h.t.Errorf("order key of %s = %d; want %d", worktree, got, key)
		}
	}
}

func wantWarning(t *testing.T, err error, holding string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), holding) {
		t.Errorf("Place() error = %v; want one holding %q", err, holding)
	}
}

func TestFlow_Place(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	run := func(name string, body func(t *testing.T, h *flowHarness)) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body(t, newFlowHarness(t))
		})
	}

	run("PlacesAndRecordsRunningNoCommand", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantEnded(1, 0)
		h.wantApplies([]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{Window: "w1", Tile: 0}}}})
		if home := ReadPlaces(h.path)["t1"].Home; home != "d2" {
			t.Errorf("home = %q; want d2", home)
		}
		if want := []string{"query", "query", "apply"}; !slices.Equal(h.events, want) {
			t.Errorf("events = %q; want %q", h.events, want)
		}
	})

	run("AWindowOfNoHubHoldsItsTile", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		h.windows = append(h.windows, planWindow(60, "d2"))
		h.tiles["d2"] = tilesHolding("w60", "", "")
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantApplies([]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{Window: "w1", Tile: 1}}}})
	})

	run("ATileTakenBeforeTheLockedQueryIsPlannedAround", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		h.onQuery = func(n int) {
			if n == 2 {
				h.windows = append(h.windows, planWindow(60, "d2"))
				h.tiles["d2"] = tilesHolding("w60", "", "")
			}
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantApplies([]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{Window: "w1", Tile: 1}}}})
	})

	run("EveryDesktopFromTheStartFullPutsTheWindowUntiledOntoTheLast", func(t *testing.T, h *flowHarness) {
		h.req.Mode = "next"
		h.parentOn("d3")
		h.windows = append(h.windows, planWindow(7, "d3"), planWindow(8, "d3"), planWindow(60, "d3"))
		h.tiles["d3"] = tilesHolding("w7", "w8", "w60")
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantEnded(1, 0)
		// An empty list, never nil: the apply script reads a list.
		h.wantApplies([]ApplyOrder{{TilingOutput: "DP", Desktop: "d3", Moved: []string{"w1"}, Snaps: []Snap{}}})
		if entry := ReadPlaces(h.path)["t1"]; entry.Home != "" || entry.LastDesktop != "d3" {
			t.Errorf("entry = %+v; want last desktop d3 and no home for a window put untiled onto the last desktop", entry)
		}
	})

	run("AWindowKWinNoLongerReportsIsLeftWhereItIs", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		h.onQuery = func(n int) {
			if n == 2 {
				h.windows = nil
			}
		}
		wantWarning(t, h.place(), "is not in KWin's report")
		h.wantEnded(0, 1)
	})

	run("AWindowThatNeverAppears", func(t *testing.T, h *flowHarness) {
		// One attempt, so the queries show the bound of one wait.
		h.flow.placeAttempts = 1
		h.windows = nil
		h.queryTakes = time.Second / 2
		wantWarning(t, h.place(), "did not appear")
		h.wantEnded(0, 1)
		for i, call := range h.queries {
			after := h.start
			if i > 0 {
				after = h.queries[i-1].at.Add(h.queryTakes)
				if pause := call.at.Sub(after); pause < time.Second {
					t.Errorf("query %d started %s after the previous one ended; want at least 1s", i, pause)
				}
			}
			if want := h.start.Add(10 * time.Second).Sub(call.at); !call.after.Equal(after) || call.within != want {
				t.Errorf("query %d = after %v within %s; want after %v within %s", i, call.after, call.within, after, want)
			}
		}
		if len(h.queries) < 2 {
			t.Errorf("queries = %d; want the window queried repeatedly", len(h.queries))
		}
	})

	run("TheLockedQueryTakesNoOlderReport", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		h.flow.acquireLock = func(path string) (*lock.FileLock, error) {
			h.now = h.now.Add(5 * time.Second)
			return lock.AcquireWriteLock(path)
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		want := queryCall{at: h.start.Add(5 * time.Second), after: h.start.Add(5 * time.Second), within: 30 * time.Second}
		if len(h.queries) != 2 || h.queries[1] != want {
			t.Errorf("queries = %+v; want a second one %+v", h.queries, want)
		}
	})

	run("ALockHeldPastTheBudget", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		holder, err := lock.AcquireWriteLock(h.flow.lockPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = holder.Release() })
		h.flow.lockWait = 50 * time.Millisecond
		wantWarning(t, h.place(), "placement lock")
		h.wantEnded(0, 1)
		if got := ReadPlaces(h.path)["t1"].LastDesktop; got != "d3" {
			t.Errorf("last desktop = %q; want d3, where the window was seen", got)
		}
		pauses := slices.DeleteFunc(slices.Clone(h.sleeps), func(d time.Duration) bool { return d != defaultRetryPause })
		if len(pauses) != defaultPlaceAttempts-1 {
			t.Errorf("sleeps = %v; want a pause of %s between each of %d attempts", h.sleeps, defaultRetryPause, defaultPlaceAttempts)
		}
	})

	// A busy script lock is met by the numbered query, or by the apply.
	busies := []struct {
		name  string
		query int
		apply bool
	}{
		{name: "ABusyScriptLockWhileTheWindowIsAwaitedIsTriedAgain", query: 1},
		{name: "ABusyScriptLockUnderThePlacementLockIsTriedAgain", query: 2},
		{name: "ABusyScriptLockAtTheApplyIsTriedAgain", apply: true},
	}
	for _, tt := range busies {
		run(tt.name, func(t *testing.T, h *flowHarness) {
			h.parentOn("d2")
			query, queries := h.flow.Query, 0
			h.flow.Query = func(ctx context.Context, tilingOutput string, after time.Time, within time.Duration) (Snapshot, time.Time, error) {
				queries++
				if queries == tt.query {
					return Snapshot{}, time.Time{}, errScriptLockBusy
				}
				return query(ctx, tilingOutput, after, within)
			}
			h.report = func(order ApplyOrder) (ApplyReport, error) {
				if tt.apply && len(h.applies) == 1 {
					return ApplyReport{}, errScriptLockBusy
				}
				return h.apply(order)
			}
			if err := h.place(); err != nil {
				t.Fatalf("Place() error = %v", err)
			}
			if home := ReadPlaces(h.path)["t1"].Home; home != "d2" {
				t.Errorf("home = %q; want d2", home)
			}
			if want := []time.Duration{defaultRetryPause}; !slices.Equal(h.sleeps, want) {
				t.Errorf("sleeps = %v; want %v", h.sleeps, want)
			}
		})
	}

	run("ARetryDoesNotWaitForTheParentAgain", func(t *testing.T, h *flowHarness) {
		h.reopen(parentName, 9)
		query := h.flow.Query
		// failedAfter is how many sleeps preceded the one failure, -1 until it happens.
		failedAfter := -1
		h.flow.Query = func(ctx context.Context, tilingOutput string, after time.Time, within time.Duration) (Snapshot, time.Time, error) {
			if failedAfter < 0 && h.now.Sub(h.start) >= defaultParentWait {
				failedAfter = len(h.sleeps)
				return Snapshot{}, time.Time{}, errScriptLockBusy
			}
			return query(ctx, tilingOutput, after, within)
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d1")
		if want := []time.Duration{defaultRetryPause}; failedAfter < 0 || !slices.Equal(h.sleeps[failedAfter:], want) {
			t.Errorf("sleeps = %v, failure after %d of them; want only %v after it", h.sleeps, failedAfter, want)
		}
	})

	run("OneLockBudgetCoversEveryAcquire", func(t *testing.T, h *flowHarness) {
		// One attempt, since each attempt has a budget of its own.
		h.flow.placeAttempts = 1
		h.parentOn("d2")
		acquires := 0
		h.flow.acquireLock = func(path string) (*lock.FileLock, error) {
			acquires++
			h.now = h.now.Add(defaultLockWait)
			return lock.AcquireWriteLock(path)
		}
		h.onQuery = func(n int) {
			if n == 2 {
				h.reopen(parentName, 19)
			}
		}
		h.onSleep = func(int) { h.parentOn("d2") }
		wantWarning(t, h.place(), "placement lock")
		h.wantEnded(0, 1)
		if acquires != 1 {
			t.Errorf("acquires = %d; want 1, the budget being spent", acquires)
		}
	})

	run("AFailedApply", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		h.report = func(ApplyOrder) (ApplyReport, error) { return ApplyReport{}, errors.New("apply broke") }
		h.onAfter = func(context.Context) {
			held, free, err := lock.TryAcquireWriteLock(h.flow.lockPath)
			if err != nil || !free {
				t.Errorf("placement lock free = %v, %v; want it released before the command", free, err)
				return
			}
			_ = held.Release()
		}
		wantWarning(t, h.place(), "apply broke")
		h.wantEnded(1, 1)
		if entry := ReadPlaces(h.path)["t1"]; entry.LastDesktop != "d3" || entry.Home != "" {
			t.Errorf("entry = %+v; want last desktop d3 and no home", entry)
		}
	})

	run("AFailedRecordRunsNoCommandForAWindowMovedIntoATile", func(t *testing.T, h *flowHarness) {
		h.req.Prime, h.req.Parent = true, ""
		dir := filepath.Dir(h.path)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		permkit.Chmod(t, dir, 0o500)
		if err := h.place(); err == nil {
			t.Error("Place() error = nil; want the failed record")
		}
		if len(h.applies) != 1 || len(h.afters) != 0 {
			t.Errorf("applies, after-place calls = %d, %d; want 1, 0", len(h.applies), len(h.afters))
		}
	})

	run("ATilingReportGivesEveryWindowItsKeyInTileOrder", func(t *testing.T, h *flowHarness) {
		// Window 4 was homed on d2 and has since been moved to d1 by hand.
		h.windows = []Window{planWindow(1, "d3"), planWindow(2, "d2"), planWindow(3, "d2"), planWindow(4, "d1")}
		// The stacking order runs against the tile order, so only the tiles give the keys.
		h.tiles["d2"] = tilesHolding("w3", "w2", "")
		for n, key := range []int{0, 1, 2, 3} {
			h.seedSitting(n+1, key)
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantKeys(map[string]int{"t3": 0, "t2": 1, "t1": 2})
		if moved := ReadPlaces(h.path)["t4"]; moved.Home != "d1" || moved.LastDesktop != "d1" {
			t.Errorf("entry of the window moved by hand = %+v; want it homed on d1", moved)
		}
	})

	run("AMinimizedWindowKeepsItsKey", func(t *testing.T, h *flowHarness) {
		minimized := planWindow(2, "d2")
		minimized.Minimized = true
		h.windows = []Window{planWindow(1, "d3"), minimized, planWindow(3, "d2")}
		h.tiles["d2"] = tilesHolding("w3", "", "")
		h.seedSitting(1, 1)
		h.seedSitting(2, 0)
		h.seedSitting(3, 2)
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantKeys(map[string]int{"t2": 0, "t3": 1, "t1": 2})
	})

	run("AWorktreeAddedDuringTheRunKeepsItsEntry", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		h.onQuery = func(n int) {
			if n == 2 {
				h.worktrees = append(h.worktrees, "t5")
				h.reopen("t5", 5)
			}
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		if added := ReadPlaces(h.path)["t5"]; added.Title != "T!" {
			t.Errorf("entry of the added worktree = %+v; want it kept with its title", added)
		}
	})

	run("AParentWithNoDesktopAnchorsAsAFallback", func(t *testing.T, h *flowHarness) {
		h.current = "d2"
		h.seed(Entry{Worktree: parentName, PID: 9, Title: "T9!", SettledBy: 9})
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d2")
		if home := ReadPlaces(h.path)["t1"].Home; home != "" {
			t.Errorf("home = %q; want none", home)
		}
	})

	run("ACancelDuringAWaitSettlesAndSkipsTheCommand", func(t *testing.T, windowWait *flowHarness) {
		windowWait.windows = nil
		parentWait := newFlowHarness(t)
		parentWait.reopen(parentName, 9)
		for wait, h := range map[string]*flowHarness{"window": windowWait, "parent": parentWait} {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h.onSleep = func(int) { cancel() }
			if err := h.flow.Place(ctx, h.req); !errors.Is(err, context.Canceled) {
				t.Errorf("Place() cancelled in the %s wait = %v; want context.Canceled", wait, err)
			}
			entry := ReadPlaces(h.path)["t1"]
			if !entry.Settled() || len(h.sleeps) != 1 || len(h.applies) != 0 || len(h.afters) != 0 {
				t.Errorf("cancelled in the %s wait: entry = %+v, sleeps %v, applies %d, after-place calls %d; want settled, one sleep, none and none",
					wait, entry, h.sleeps, len(h.applies), len(h.afters))
			}
		}
	})

	run("TheCommandsErrorJoinsTheWarning", func(t *testing.T, h *flowHarness) {
		h.windows = nil
		h.afterErr = errors.New("command broke")
		err := h.place()
		wantWarning(t, err, "did not appear")
		if !errors.Is(err, h.afterErr) {
			t.Errorf("Place() error = %v; want it to wrap the command's error", err)
		}
	})

	run("OffRecordsTheLockedSnapshot", func(t *testing.T, h *flowHarness) {
		h.req.Mode = "off"
		h.onQuery = func(n int) {
			if n == 2 {
				h.windows = []Window{planWindow(1, "d2")}
			}
		}
		var atCommand Entry
		h.onAfter = func(context.Context) { atCommand = ReadPlaces(h.path)["t1"] }
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantEnded(0, 1)
		if atCommand.Home != "d2" || !atCommand.Settled() {
			t.Errorf("entry at the command = %+v; want it settled with home d2", atCommand)
		}
		entry := ReadPlaces(h.path)["t1"]
		if entry.LastDesktop != "d2" || entry.Home != "d2" || entry.Output != "DP" {
			t.Errorf("entry = %+v; want last desktop and home d2 on DP", entry)
		}
		if want := []string{"query", "query", "after"}; !slices.Equal(h.events, want) {
			t.Errorf("events = %q; want %q", h.events, want)
		}
	})

	run("OffKeepsTheHomeAnotherPlacementSet", func(t *testing.T, h *flowHarness) {
		h.req.Mode = "off"
		h.onQuery = func(n int) {
			if n != 1 {
				return
			}
			other := newFlowHarness(t)
			other.path, other.req.BoltDir = h.path, h.req.BoltDir
			other.req.Worktree, other.req.PID, other.req.Title = "t2", 2, "T2!"
			other.flow.lockPath = h.flow.lockPath
			other.windows = []Window{planWindow(2, "d1")}
			other.parentOn("d2")
			if err := other.place(); err != nil {
				t.Errorf("other Place() error = %v", err)
			}
			h.windows = []Window{planWindow(1, "d3"), planWindow(2, "d2")}
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		if entry := ReadPlaces(h.path)["t2"]; entry.Home != "d2" || entry.LastDesktop != "d2" {
			t.Errorf("other entry = %+v; want home d2 as its apply set it", entry)
		}
	})

	run("AFailedProbeLeavesTheWindow", func(t *testing.T, h *flowHarness) {
		h.tiled = false
		wantWarning(t, h.place(), "unsupported")
		h.wantEnded(0, 1)
	})

	run("NoTilingOutputLeavesTheWindow", func(t *testing.T, h *flowHarness) {
		h.flow.Query = func(context.Context, string, time.Time, time.Duration) (Snapshot, time.Time, error) {
			return Snapshot{}, time.Time{}, fmt.Errorf("%w: %q", ErrNoTilingOutput, "DP")
		}
		wantWarning(t, h.place(), `"DP"`)
		h.wantEnded(0, 1)
	})

	run("AHomedWindowDoesNotWaitForItsParent", func(t *testing.T, h *flowHarness) {
		h.seed(homed(1, "d2", 0))
		h.reopen(parentName, 9)
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d2")
		if len(h.sleeps) != 0 {
			t.Errorf("sleeps = %v; want none", h.sleeps)
		}
	})

	run("AHomeGoneUnderTheLockWaitsForTheParent", func(t *testing.T, h *flowHarness) {
		h.seed(homed(1, "d3", 0))
		h.reopen(parentName, 9)
		h.onQuery = func(n int) {
			if n == 2 {
				h.desktops = h.desktops[:2]
				h.windows = []Window{planWindow(1, "d1")}
			}
		}
		h.onSleep = func(int) { h.parentOn("d2") }
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d2")
		if len(h.sleeps) != 1 {
			t.Errorf("sleeps = %v; want one wait for the parent", h.sleeps)
		}
		if home := ReadPlaces(h.path)["t1"].Home; home != "d2" {
			t.Errorf("home = %q; want d2 in place of the gone desktop", home)
		}
	})

	run("ThePrimeStartsAtTheCurrentDesktopWithoutWaiting", func(t *testing.T, h *flowHarness) {
		h.req.Prime, h.req.Parent, h.req.Mode, h.current = true, "", "next", "d2"
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d2")
		if len(h.sleeps) != 0 {
			t.Errorf("sleeps = %v; want none", h.sleeps)
		}
	})

	run("AParentSettlingDuringTheWaitAnchorsTheWindow", func(t *testing.T, h *flowHarness) {
		h.reopen(parentName, 9)
		h.onSleep = func(n int) {
			if n == 2 {
				h.parentOn("d3")
			}
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d3")
	})

	run("AParentUnsettledUnderTheLockIsWaitedForAgain", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		h.onQuery = func(n int) {
			if n == 2 {
				h.reopen(parentName, 19)
			}
		}
		h.onSleep = func(int) { h.parentOn("d3") }
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d3")
	})

	run("EveryReturnSharesOneParentBound", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		h.onQuery = func(n int) {
			if n > 1 {
				h.reopen(parentName, 19)
			}
		}
		h.onSleep = func(int) { h.parentOn("d2") }
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d1")
		if elapsed := h.now.Sub(h.start); elapsed < defaultParentWait || elapsed > defaultParentWait+time.Second {
			t.Errorf("waited %s; want the one bound of %s", elapsed, defaultParentWait)
		}
		if home := ReadPlaces(h.path)["t1"].Home; home != "" {
			t.Errorf("home = %q; want none for a window anchored past the bound", home)
		}
	})

	run("NoParentEntryFallsBackWithinTheAbsentBound", func(t *testing.T, h *flowHarness) {
		h.req.Mode = "next"
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantEnded(1, 0)
		h.wantTarget("d2")
		if home := ReadPlaces(h.path)["t1"].Home; home != "" {
			t.Errorf("home = %q; want none", home)
		}
		want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 3 * time.Second}
		if !slices.Equal(h.sleeps, want) {
			t.Errorf("sleeps = %v; want %v, ending at the 10s absent bound", h.sleeps, want)
		}
	})

	run("AnUnsettledParentIsPolledWithBackoff", func(t *testing.T, h *flowHarness) {
		h.current = "d2"
		h.reopen(parentName, 9)
		h.onSleep = func(n int) {
			if n == 5 {
				h.reopen("t4", 4)
			}
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d2")
		want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second, time.Second, 2 * time.Second}
		if len(h.sleeps) < len(want) || !slices.Equal(h.sleeps[:len(want)], want) {
			t.Errorf("sleeps = %v; want them to start %v", h.sleeps, want)
		}
	})

	run("AParentRecordedLateIsWaitedForPastTheAbsentBound", func(t *testing.T, h *flowHarness) {
		h.onSleep = func(n int) {
			switch n {
			case 1:
				h.reopen(parentName, 9)
			case 5:
				h.parentOn("d3")
			}
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d3")
		if elapsed := h.now.Sub(h.start); elapsed != 16*time.Second {
			t.Errorf("waited %s; want 16s, until the parent settled", elapsed)
		}
	})

	run("AWindowShowingLateIsPlacedOnALaterAttempt", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		h.windows = nil
		h.onSleep = func(n int) {
			if h.sleeps[n-1] == defaultRetryPause {
				h.windows = []Window{planWindow(1, "d3")}
			}
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantEnded(1, 0)
		h.wantTarget("d2")
		pauses := slices.DeleteFunc(slices.Clone(h.sleeps), func(d time.Duration) bool { return d != defaultRetryPause })
		if len(pauses) != 1 {
			t.Errorf("sleeps = %v; want one pause of %s before the second attempt", h.sleeps, defaultRetryPause)
		}
	})

	run("AWindowThatNeverAppearsIsTriedEveryAttempt", func(t *testing.T, h *flowHarness) {
		h.windows = nil
		wantWarning(t, h.place(), "did not appear")
		h.wantEnded(0, 1)
		pauses := slices.DeleteFunc(slices.Clone(h.sleeps), func(d time.Duration) bool { return d != defaultRetryPause })
		if len(pauses) != defaultPlaceAttempts-1 {
			t.Errorf("sleeps = %v; want a pause of %s between each of %d attempts", h.sleeps, defaultRetryPause, defaultPlaceAttempts)
		}
	})

	run("AStandInAnchorIsTheDesktopOfTheParentsShownWindow", func(t *testing.T, h *flowHarness) {
		h.reopen(parentName, 9)
		parent := planWindow(9, "d2")
		parent.Caption = "T! — Konsole"
		h.windows = append(h.windows, parent)
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantTarget("d2")
		if home := ReadPlaces(h.path)["t1"].Home; home != "" {
			t.Errorf("home = %q; want none for a window placed from a stand-in anchor", home)
		}
	})

	// The operator views d2, where two windows of the hub sit in tiles, while the parent's window, with no entry, is on d1.
	run("NextFromAParentWithNoEntryCountsFromItsTitledWindow", func(t *testing.T, h *flowHarness) {
		h.req.Mode = "next"
		h.req.ParentTitle = "ORCH [ly:P0] root"
		h.current = "d2"
		parent := planWindow(9, "d1")
		parent.Caption = "ORCH [ly:P0] root — Konsole"
		h.windows = []Window{planWindow(1, "d3"), planWindow(2, "d2"), planWindow(3, "d2"), parent}
		h.tiles["d2"] = tilesHolding("w2", "w3", "")
		for n := 2; n <= 3; n++ {
			h.seed(Entry{Worktree: "t" + strconv.Itoa(n), PID: n, Title: "T" + strconv.Itoa(n) + "!", SettledBy: n, LastDesktop: "d2"})
		}
		if err := h.place(); err != nil {
			t.Fatalf("Place() error = %v", err)
		}
		h.wantApplies([]ApplyOrder{{TilingOutput: "DP", Desktop: "d2", Moved: []string{"w1"}, Snaps: []Snap{{Window: "w1", Tile: 2}}}})
	})

	run("ACancelBeforeTheCommandSkipsIt", func(t *testing.T, h *flowHarness) {
		h.parentOn("d2")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h.report = func(ApplyOrder) (ApplyReport, error) {
			cancel()
			return ApplyReport{}, ctx.Err()
		}
		if err := h.flow.Place(ctx, h.req); !errors.Is(err, context.Canceled) {
			t.Errorf("Place() error = %v; want context.Canceled", err)
		}
		if entry := ReadPlaces(h.path)["t1"]; !entry.Settled() || len(h.afters) != 0 {
			t.Errorf("entry, after-place calls = %+v, %d; want settled and none", entry, len(h.afters))
		}
	})

	run("ACancelDuringTheCommandReachesIt", func(t *testing.T, h *flowHarness) {
		h.req.Mode = "off"
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var inCommand error
		h.onAfter = func(commandCtx context.Context) {
			cancel()
			inCommand = commandCtx.Err()
		}
		if err := h.flow.Place(ctx, h.req); err != nil {
			t.Errorf("Place() error = %v", err)
		}
		if !errors.Is(inCommand, context.Canceled) {
			t.Errorf("command context error = %v; want context.Canceled", inCommand)
		}
	})

	t.Run("TwoFlowsApplyInTurn", func(t *testing.T) {
		t.Parallel()
		first, second := newFlowHarness(t), newFlowHarness(t)
		second.flow.lockPath = first.flow.lockPath
		for _, h := range []*flowHarness{first, second} {
			h.req.Prime, h.req.Parent = true, ""
		}
		var applying atomic.Int32
		inFirstApply := make(chan struct{})
		secondAtTheLock := make(chan struct{})
		apply := func(wait func()) func(ApplyOrder) (ApplyReport, error) {
			return func(ApplyOrder) (ApplyReport, error) {
				if applying.Add(1) != 1 {
					t.Error("two applies ran at once")
				}
				wait()
				applying.Add(-1)
				return ApplyReport{}, nil
			}
		}
		first.report = apply(func() {
			held, free, err := lock.TryAcquireWriteLock(first.flow.lockPath)
			if err != nil || free {
				t.Errorf("placement lock free during an apply = %v, %v; want it held", free, err)
			}
			if free {
				_ = held.Release()
			}
			close(inFirstApply)
			<-secondAtTheLock
		})
		second.report = apply(func() {})
		second.flow.acquireLock = func(path string) (*lock.FileLock, error) {
			close(secondAtTheLock)
			return lock.AcquireWriteLock(path)
		}

		firstDone := make(chan error)
		go func() { firstDone <- first.place() }()
		<-inFirstApply
		if err := second.place(); err != nil {
			t.Errorf("second Place() error = %v", err)
		}
		if err := <-firstDone; err != nil {
			t.Errorf("first Place() error = %v", err)
		}
		if len(first.applies) != 1 || len(second.applies) != 1 {
			t.Errorf("applies = %d, %d; want 1, 1", len(first.applies), len(second.applies))
		}
	})
}

// TestFlow_PlaceLogsAnArmedScriptThatNeverSawItsWindow is not parallel: it captures the process-wide logger.
func TestFlow_PlaceLogsAnArmedScriptThatNeverSawItsWindow(t *testing.T) {
	tiergate.Require(t, 0)

	logs := logcapture.CaptureVerbose(t)
	h := newFlowHarness(t)
	h.parentOn("d2")
	h.req.Armed, h.disarmErr = "lym-kwinplace-armed", errors.Join(ErrScriptMissedWindow, errors.New("unload broke"))
	if err := h.place(); err != nil {
		t.Fatalf("Place() error = %v", err)
	}
	got := logs.String()
	for _, want := range []string{"still loaded when it was disarmed", "T1!", "unload broke"} {
		if !strings.Contains(got, want) {
			t.Errorf("logs = %q; want them to hold %q", got, want)
		}
	}
}

func TestFlow_PlaceDisarmsTheArmedScript(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const plugin = "lym-kwinplace-armed"
	tests := []struct {
		name      string
		armed     string
		shows     bool
		disarmErr error
		want      []string
	}{
		{name: "AShowingWindowUnloadsTheScriptOnce", armed: plugin, shows: true, want: []string{plugin}},
		{name: "AWindowThatNeverShowsUnloadsTheScriptOnceAtTheEnd", armed: plugin, want: []string{plugin}},
		{name: "NoArmedScriptUnloadsNothing", shows: true},
		{name: "AFailedUnloadIsOnlyLogged", armed: plugin, shows: true, disarmErr: errors.New("unload broke"), want: []string{plugin}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newFlowHarness(t)
			h.parentOn("d2")
			h.req.Armed, h.disarmErr = tt.armed, tt.disarmErr
			if !tt.shows {
				h.windows = nil
			}
			err := h.place()
			if tt.shows && err != nil {
				t.Errorf("Place() error = %v; want nil", err)
			}
			if !tt.shows {
				wantWarning(t, err, "did not appear")
			}
			if !slices.Equal(h.disarms, tt.want) {
				t.Errorf("unloaded scripts = %q; want %q", h.disarms, tt.want)
			}
			if tt.want == nil {
				return
			}
			disarmAt := slices.Index(h.events, "disarm "+plugin)
			if tt.shows {
				if applyAt := slices.Index(h.events, "apply"); disarmAt > applyAt {
					t.Errorf("events = %q; want the unload before the apply", h.events)
				}
			} else if disarmAt != len(h.events)-2 {
				t.Errorf("events = %q; want the unload after every query, just before the command", h.events)
			}
		})
	}
}
