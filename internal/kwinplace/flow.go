// flow.go runs one window's placement: its wait, its move into a tile of a desktop, its record and what follows them.

package kwinplace

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// placementLockFileName is the lock that makes the placements of every hub on a machine take their turn.
const placementLockFileName = "kwinplace.lock"

// The production bounds of a placement.
const (
	defaultWindowWait    = 10 * time.Second
	defaultLockWait      = 120 * time.Second
	defaultPlaceAttempts = 3
	defaultRetryPause    = 5 * time.Second
)

// windowQueryPause is the least time between one query for a new window ending and the next starting.
const windowQueryPause = time.Second

// Request is one window to place, with the facts of its hub that the placement reads.
type Request struct {
	// BoltDir is the hub's Bolt checkout, under which the remembered places are kept.
	BoltDir string
	// Worktree, Title and PID name the window.
	Worktree string
	Title    string
	PID      int
	// Prime reports that the window is the prime worktree's own.
	Prime bool
	// Parent is the name of the worktree whose orch's window this one counts from, "" only for the prime's own window.
	Parent string
	// ParentClients returns the process ids of the terminal clients attached to the parent orch's session.
	// It is nil for the prime's own window, which has no parent.
	ParentClients func() ([]int, error)
	// Mode is the window placement mode in force: off, same or next.
	Mode string
	// ModeFrom names the key and the place that set Mode, for the placement's log.
	ModeFrom string
	// Worktrees lists every worktree the hub has, as it stands when called.
	Worktrees func() ([]string, error)
	// Armed is the plugin name of the script loaded before the window's launch to put it on its desktop, "" for none.
	Armed string
}

// Mode returns the window placement mode in force: the task's own value, or the machine's when the task inherits.
func Mode(perTask, machine string) string {
	if perTask != beamsetting.WindowPlacementInherit {
		return perTask
	}
	return machine
}

// Flow places windows through its function fields, which act on the desktop.
type Flow struct {
	Query            func(ctx context.Context, tilingOutput string, after time.Time, within time.Duration) (Snapshot, time.Time, error)
	Apply            func(ctx context.Context, order ApplyOrder) (ApplyReport, error)
	Arm              func(ctx context.Context, tilingOutput, desktop, title string, within time.Duration) (string, error)
	Disarm           func(ctx context.Context, plugin string) error
	ReadTilingOutput func(ctx context.Context) (string, error)

	afterPlace func(ctx context.Context) error
	// parentPID returns the parent process of a process, and false when it is not known.
	parentPID   func(pid int) (int, bool)
	now         func() time.Time
	sleep       func(ctx context.Context, d time.Duration)
	lockPath    string
	acquireLock func(path string) (*lock.FileLock, error)

	windowWait time.Duration
	lockWait   time.Duration
	// placeAttempts is how many times a placement is tried while it fails for want of its window or of a lock.
	placeAttempts int
	retryPause    time.Duration
}

// NewFlow returns a flow that places windows through runner.
// It calls afterPlace, once the placement has ended, for each window it does not move.
func NewFlow(runner *Runner, afterPlace func(ctx context.Context) error) Flow {
	return Flow{
		Query:            runner.Query,
		Apply:            runner.Apply,
		Arm:              runner.Arm,
		Disarm:           runner.Disarm,
		ReadTilingOutput: runner.ReadTilingOutput,
		afterPlace:       afterPlace,
		parentPID:        proc.ParentPID,
		now:              time.Now,
		sleep:            sleepWithin,
		lockPath:         filepath.Join(runner.stateDir, placementLockFileName),
		acquireLock:      lock.AcquireWriteLock,
		windowWait:       defaultWindowWait,
		lockWait:         defaultLockWait,
		placeAttempts:    defaultPlaceAttempts,
		retryPause:       defaultRetryPause,
	}
}

// sleepWithin sleeps for d, or until ctx ends.
func sleepWithin(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

// transientError is a failure that a later attempt of the placement may not meet.
type transientError struct{ error }

// Unwrap returns the error it wraps, for errors.Is and errors.As.
func (e transientError) Unwrap() error { return e.error }

// worthRetrying reports whether a later attempt may not meet the failure err.
// A busy script lock always counts, since a script run that meets it has loaded no script.
func worthRetrying(err error) bool {
	return errors.As(err, new(transientError)) || errors.Is(err, errScriptLockBusy)
}

// flowRun is what one placement knows about its window.
type flowRun struct {
	req          Request
	placesPath   string
	tilingOutput string
	// seenOn is the one desktop the latest snapshot showed the window on, "" for none.
	seenOn string
	// recorded reports that the window's place has been written, which also settles its entry.
	recorded bool
	// applied reports that the window was moved to its desktop, whether or not that was then recorded.
	applied bool
	// disarmed reports that the unload of the script armed before the launch has been tried, whether or not it succeeded.
	disarmed bool
	// lockBudget is what is left of the time the attempt may spend waiting for the lock.
	lockBudget time.Duration
}

// Place records the window of req, places it and remembers where it landed.
// It retries a placement that fails for want of the window or a lock, a few times.
// Every way the placement can end leaves the window's entry settled.
// The one exception is an entry a newer window of the worktree has taken.
// The script armed before the launch is unloaded once the window shows, or once the placement ends.
// It calls the callback the flow was built with for a window it did not move, unless ctx has ended.
// A window it moved gets no call, since what the callback runs may move it off that desktop.
// An apply that fails counts as no move, even if it moved the window before failing.
// Place returns the reason the window was not placed, joined with that callback's error when it runs.
// If ctx has ended, Place returns ctx's error when there is no reason.
// The window itself stays open.
func (f Flow) Place(ctx context.Context, req Request) error {
	run := &flowRun{req: req, placesPath: PlacesPath(req.BoltDir)}
	if err := RecordOpen(run.placesPath, req.Worktree, req.PID, req.Title, f.now()); err != nil {
		logger.Warn("kwinplace: window not recorded", "worktree", req.Worktree, "error", err)
	}
	var warning error
	for attempt := 1; ; attempt++ {
		run.lockBudget = f.lockWait
		warning = f.placeWindow(ctx, run)
		if warning == nil || attempt >= f.placeAttempts || ctx.Err() != nil || !worthRetrying(warning) {
			break
		}
		logger.Info("kwinplace: placement failed, trying again", "worktree", req.Worktree, "attempt", attempt, "reason", warning)
		f.sleep(ctx, f.retryPause)
	}
	f.disarm(ctx, run)
	if !run.recorded {
		if err := Settle(run.placesPath, req.Worktree, req.PID, run.seenOn, f.now()); err != nil {
			logger.Warn("kwinplace: window's entry not settled", "worktree", req.Worktree, "error", err)
		}
	}
	if ctx.Err() != nil {
		return cmp.Or(warning, ctx.Err())
	}
	if run.applied {
		return warning
	}
	return errors.Join(warning, f.afterPlace(ctx))
}

// placeWindow places the window under the placement lock, once it shows.
func (f Flow) placeWindow(ctx context.Context, run *flowRun) error {
	tilingOutput, err := f.ReadTilingOutput(ctx)
	if err != nil {
		return fmt.Errorf("kwinplace: read the tiling screen: %w", err)
	}
	run.tilingOutput = tilingOutput
	if err := f.awaitWindow(ctx, run); err != nil {
		return err
	}
	f.disarm(ctx, run)

	held, err := f.takeLock(ctx, run)
	if err != nil {
		return err
	}
	defer func() {
		if err := held.Release(); err != nil {
			logger.Warn("kwinplace: placement lock not released", "path", f.lockPath, "error", err)
		}
	}()
	return f.placeLocked(ctx, run)
}

// disarm unloads, once, the script loaded before the launch to put the window on its desktop.
// That script unloads itself once it has moved the window, so this unloads only one that never saw it.
// A failure is only logged, since the script moves no window but the one it was loaded for.
// So is a script still loaded when disarmed, since it has then not moved its window.
func (f Flow) disarm(ctx context.Context, run *flowRun) {
	if run.req.Armed == "" || run.disarmed {
		return
	}
	run.disarmed = true
	err := f.Disarm(ctx, run.req.Armed)
	switch {
	case errors.Is(err, ErrScriptMissedWindow):
		logger.Warn("kwinplace: the script armed before the launch was still loaded when it was disarmed, so it did not move the window",
			"worktree", run.req.Worktree, "title", run.req.Title, "error", err)
	case err != nil:
		logger.Warn("kwinplace: the script armed before the launch was not seen to unload", "worktree", run.req.Worktree, "error", err)
	}
}

// awaitWindow returns once a snapshot shows the window.
func (f Flow) awaitWindow(ctx context.Context, run *flowRun) error {
	// A shared report counts only if it ended after the previous query of this wait, or after the wait began.
	after := f.now()
	deadline := after.Add(f.windowWait)
	for first := true; ; first = false {
		remaining := deadline.Sub(f.now())
		if remaining <= 0 {
			return transientError{fmt.Errorf("kwinplace: window %q did not appear in KWin within %s", run.req.Title, f.windowWait)}
		}
		snap, _, err := f.Query(ctx, run.tilingOutput, after, remaining)
		if err != nil {
			return err
		}
		run.see(snap)
		if first && !snap.PerDesktopTiling {
			return errors.New("kwinplace: window placement is unsupported: KWin does not tile each desktop on its own")
		}
		if _, found := windowIn(snap, run.req.PID, run.req.Title); found {
			return nil
		}
		after = f.now()
		f.sleep(ctx, windowQueryPause)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

// takeLock returns the placement lock, taken within the lock wait the run has left, and charges the wait to the run.
func (f Flow) takeLock(ctx context.Context, run *flowRun) (*lock.FileLock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	busy := func() error {
		return transientError{fmt.Errorf("kwinplace: placement lock %s not free within %s of waiting (%s)", f.lockPath, f.lockWait, lock.HolderNote(f.lockPath))}
	}
	if run.lockBudget <= 0 {
		return nil, busy()
	}
	started := f.now()
	held, taken, err := acquireWithin(ctx, f.lockPath, run.lockBudget, f.acquireLock)
	run.lockBudget -= f.now().Sub(started)
	if err != nil {
		return nil, fmt.Errorf("kwinplace: placement lock: %w", err)
	}
	if !taken {
		return nil, busy()
	}
	return held, nil
}

// placeLocked places the window from a fresh snapshot and records where it landed, for a caller holding the placement lock.
// A window that counts from its parent orch's window while that window is not found stays where it opened.
// It is recorded there without taking it as its home, and the log says why.
func (f Flow) placeLocked(ctx context.Context, run *flowRun) error {
	snap, _, err := f.Query(ctx, run.tilingOutput, f.now(), defaultScriptLockWait)
	if err != nil {
		return err
	}
	run.see(snap)
	places := ReadPlaces(run.placesPath)
	req := run.req
	if req.Mode == beamsetting.WindowPlacementOff {
		logger.Info("kwinplace: planned the window's place",
			"worktree", req.Worktree, "mode", req.Mode, "mode_from", req.ModeFrom,
			"target", snap.desktopLabel(run.seenOn), "reason", "the mode is off, so the window stays where it opened")
		return run.record(reportUpdateFrom(snap, run.tilingOutput, ApplyReport{}, places, req, Placement{}, false, f.now()))
	}

	window, open := windowIn(snap, req.PID, req.Title)
	if !open {
		return fmt.Errorf("kwinplace: window left where it is: window %q is not in KWin's report", req.Title)
	}
	anchor, anchorFrom := snap.CurrentDesktop, "the current desktop"
	switch {
	case run.needsAnchor(snap, places):
		orch, why := f.orchAnchor(req, snap)
		if orch == "" {
			logger.Info("kwinplace: planned the window's place",
				"worktree", req.Worktree, "mode", req.Mode, "mode_from", req.ModeFrom, "parent", req.Parent,
				"target", snap.desktopLabel(run.seenOn), "reason", "the window stays where it opened: "+why)
			return run.record(reportUpdateFrom(snap, run.tilingOutput, ApplyReport{}, places, req, Placement{}, true, f.now()))
		}
		anchor, anchorFrom = orch, "the parent orch's window"
	case !req.Prime:
		anchor, anchorFrom = "", "none, the window starts at its home"
	}

	plan := Plan(PlanInput{
		Snapshot:     snap,
		Places:       places,
		Mode:         req.Mode,
		TilingOutput: run.tilingOutput,
		Worktree:     req.Worktree,
		Window:       window.InternalID,
		Prime:        req.Prime,
		Anchor:       anchor,
	})
	logger.Info("kwinplace: planned the window's place",
		"worktree", req.Worktree, "mode", req.Mode, "mode_from", req.ModeFrom,
		"anchor", snap.desktopLabel(anchor), "anchor_from", anchorFrom,
		"target", snap.desktopLabel(plan.Target), "reason", plan.Reason)
	if plan.Target == "" {
		return fmt.Errorf("kwinplace: window left where it is: %s", plan.Warning)
	}
	// Never nil: the apply script reads a list.
	snaps := []Snap{}
	if plan.Tile >= 0 {
		snaps = append(snaps, Snap{Window: window.InternalID, Tile: plan.Tile})
	}
	report, err := f.Apply(ctx, ApplyOrder{
		TilingOutput: run.tilingOutput,
		Desktop:      plan.Target,
		Moved:        []string{window.InternalID},
		Snaps:        snaps,
	})
	if err != nil {
		return err
	}
	run.applied = true
	logPlaced(snap, req.Worktree, run.tilingOutput, plan, window.InternalID, report)
	return run.record(reportUpdateFrom(snap, run.tilingOutput, report, places, req, plan, false, f.now()))
}

// logPlaced logs the desktops, output and tile the apply's report shows the moved window in, beside the planned ones.
// A tile is an index among the target desktop's tiles, -1 for none of them.
// A window on every desktop is logged on "all", and one the report leaves out on "not reported".
func logPlaced(snap Snapshot, worktree, tilingOutput string, plan Placement, windowID string, report ApplyReport) {
	desktop, output, tile, tiled := "not reported", "not reported", -1, false
	if i := slices.IndexFunc(report.Windows, func(w AppliedWindow) bool { return w.InternalID == windowID }); i >= 0 {
		placed := report.Windows[i]
		labels := []string{}
		for _, id := range placed.Desktops {
			labels = append(labels, snap.desktopLabel(id))
		}
		desktop, output, tile, tiled = cmp.Or(strings.Join(labels, ","), "all"), placed.Output, placed.Zone, placed.Tiled
	}
	logger.Info("kwinplace: placed the window",
		"worktree", worktree, "desktop", desktop, "output", output, "tile", tile, "tiled", tiled,
		"planned_desktop", snap.desktopLabel(plan.Target), "planned_output", tilingOutput, "planned_tile", plan.Tile)
}

// orchAnchor returns the desktop of the parent orch's window as snap shows it, and "" with the reason when none is found.
func (f Flow) orchAnchor(req Request, snap Snapshot) (desktop, why string) {
	clients, err := req.ParentClients()
	if err != nil {
		return "", fmt.Sprintf("the terminal clients of the session of %q were not listed: %v", req.Parent, err)
	}
	return OrchDesktop(snap, clients, f.parentPID)
}

// see records the one desktop the window sits on in snap, or "" unless it sits on exactly one.
func (r *flowRun) see(snap Snapshot) {
	window, _ := windowIn(snap, r.req.PID, r.req.Title)
	r.seenOn = desktopOf(window)
}

// needsAnchor reports whether the window's desktop is counted from its parent orch's window.
// That is so only for a window that is placed, is not the prime's own and has no home desktop in snap.
func (r *flowRun) needsAnchor(snap Snapshot, places Places) bool {
	if r.req.Prime || r.req.Mode == beamsetting.WindowPlacementOff {
		return false
	}
	return snap.homeOf(places[r.req.Worktree]) == ""
}

// record writes update to the places file and returns the error of the write.
// It marks the run recorded only when the write succeeds.
func (r *flowRun) record(update ReportUpdate) error {
	if err := RecordReport(r.placesPath, update); err != nil {
		return err
	}
	r.recorded = true
	return nil
}

// windowIn returns the window in snap that matches pid and title, and reports whether there is one.
func windowIn(snap Snapshot, pid int, title string) (Window, bool) {
	i := slices.IndexFunc(snap.Windows, func(w Window) bool { return w.Matches(pid, title) })
	if i < 0 {
		return Window{}, false
	}
	return snap.Windows[i], true
}

// desktopOf returns the one desktop the window sits on, "" when it sits on several or on all.
func desktopOf(window Window) string {
	if len(window.Desktops) != 1 {
		return ""
	}
	return window.Desktops[0]
}

// reportUpdateFrom returns what a placement learned about the hub's windows.
// snap and places are what was read under the placement lock.
// A zero plan and report mean nothing was moved, and the placed window is then recorded where snap shows it.
// unanchored reports that the window was left where it opened for want of its parent orch's window.
func reportUpdateFrom(snap Snapshot, tilingOutput string, report ApplyReport, places Places, req Request, plan Placement, unanchored bool, now time.Time) ReportUpdate {
	windows := slices.Clone(snap.Windows)
	for i, window := range windows {
		for _, applied := range report.Windows {
			if applied.InternalID == window.InternalID {
				windows[i].Desktops, windows[i].Frame = applied.Desktops, applied.Frame
			}
		}
	}

	onDesktop := map[string][]Window{}
	for _, window := range windows {
		if desktop := desktopOf(window); desktop != "" {
			onDesktop[desktop] = append(onDesktop[desktop], window)
		}
	}
	order := map[string]int{}
	for desktop, sitting := range onDesktop {
		tiles := snap.Tiles[desktop]
		if desktop == plan.Target {
			tiles = report.Tiles
		}
		for i, id := range CurrentOrder(tiles, sitting) {
			order[id] = i
		}
	}

	entry := places[req.Worktree]
	update := ReportUpdate{
		Worktree:   req.Worktree,
		PID:        req.PID,
		Overflowed: plan.Overflowed,
		Unanchored: unanchored,
		HomeGone:   entry.Home != "" && snap.homeOf(entry) == "",
		Now:        now,
		Worktrees:  req.Worktrees,
		Desktops:   snap.Desktops,
	}
	if plan.Target != "" {
		update.Landed, update.Output = plan.Target, tilingOutput
	}
	remembered := slices.Sorted(maps.Keys(places))
	for _, window := range windows {
		worktree := req.Worktree
		if window.Matches(req.PID, req.Title) {
			if plan.Target == "" {
				update.Landed, update.Output = desktopOf(window), window.Output
			}
		} else {
			i := slices.IndexFunc(remembered, func(name string) bool {
				return name != req.Worktree && window.Matches(places[name].PID, places[name].Title)
			})
			if i < 0 {
				continue
			}
			worktree = remembered[i]
		}
		update.Windows = append(update.Windows, SeenWindow{Worktree: worktree, Desktop: desktopOf(window), Order: order[window.InternalID], Minimized: window.Minimized})
	}
	return update
}
