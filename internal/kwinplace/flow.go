// flow.go runs one window's placement: its waits, its move into a desktop's grid, its record and what follows them.

package kwinplace

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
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
	defaultWindowWait       = 10 * time.Second
	defaultParentWait       = 180 * time.Second
	defaultParentAbsentWait = 10 * time.Second
	defaultLockWait         = 120 * time.Second
	defaultPlaceAttempts    = 3
	defaultRetryPause       = 5 * time.Second
)

// windowQueryPause is the least time between one query for a new window ending and the next starting.
const windowQueryPause = time.Second

// Request is one window to place, with the facts of its hub that the placement reads.
type Request struct {
	// BoltDir is the hub's Bolt checkout, under which the remembered places are kept.
	BoltDir string
	// OtherBoltDirs are the Bolt checkouts of the machine's other hubs.
	// The windows their remembered places name take up room on a desktop as the hub's own do.
	// They also keep a zone in the grid built there.
	OtherBoltDirs []string
	// Worktree, Title and PID name the window.
	Worktree string
	Title    string
	PID      int
	// Prime reports that the window is the prime worktree's own.
	Prime bool
	// PrimeWorktree is the name of the hub's prime worktree.
	// Its window is homed where it was planned with no step from a parent, so it never marks where the hub's windows start.
	PrimeWorktree string
	// Parent is the name of the worktree whose window this one is placed from, "" only for the prime's own window.
	Parent string
	// ParentTitle is the title the parent's window opens with, "" when it is not known.
	// It finds the parent's window while the places file holds no entry of the parent.
	ParentTitle string
	// Mode is the window placement mode in force: off, same or next.
	Mode string
	// ModeOf returns the window placement mode in force for the window of any worktree of the hub.
	// A window of another worktree moves off a desktop over its capacity only while its mode is not off.
	ModeOf func(worktree string) (string, error)
	// MinTileWidth and MinTileHeight are the smallest zone a grid may have, both positive.
	MinTileWidth  int
	MinTileHeight int
	// Worktrees lists every worktree the hub has, as it stands when called.
	Worktrees func() ([]string, error)
	// WhenPlaced is called once the placement of a window put in a desktop's grid and recorded there has ended.
	// It is nil for none.
	// It is told that desktop's id.
	WhenPlaced func(desktop string)
}

// homeIsCounted reports whether the home of the worktree's window lies one step past its parent's desktop:
// the worktree is not the prime and its window placement mode is next.
// A worktree whose mode cannot be read does not count.
func (r Request) homeIsCounted(worktree string) bool {
	if worktree == r.PrimeWorktree || r.ModeOf == nil {
		return false
	}
	mode, err := r.ModeOf(worktree)
	return err == nil && mode == beamsetting.WindowPlacementNext
}

// Mode returns the window placement mode in force: the task's own value unless it is empty, else the machine's.
func Mode(perTask, machine string) string {
	if perTask != beamsetting.WindowPlacementInherit {
		return perTask
	}
	return machine
}

// Flow places windows.
// Query, Apply, CreateDesktops and ReadTilingOutput are its calls into the screen session.
type Flow struct {
	Query            func(ctx context.Context, tilingOutput string, after time.Time, within time.Duration) (Snapshot, time.Time, error)
	Apply            func(ctx context.Context, order ApplyOrder) (ApplyReport, error)
	CreateDesktops   func(ctx context.Context, create []NewDesktop) error
	ReadTilingOutput func(ctx context.Context) (string, error)

	afterPlace  func(ctx context.Context) error
	now         func() time.Time
	sleep       func(ctx context.Context, d time.Duration)
	isAlive     func(pid int) bool
	lockPath    string
	acquireLock func(path string) (*lock.FileLock, error)

	windowWait time.Duration
	parentWait time.Duration
	// parentAbsentWait bounds the wait for a parent while the places file holds no entry of it.
	parentAbsentWait time.Duration
	lockWait         time.Duration
	// placeAttempts is how many times a placement or a regrid is tried while it fails for want of its window or of a lock.
	placeAttempts int
	retryPause    time.Duration
}

// NewFlow returns the flow that places windows through runner.
// It calls afterPlace once the placement of a window it did not move into a grid has ended.
func NewFlow(runner *Runner, afterPlace func(ctx context.Context) error) Flow {
	return Flow{
		Query:            runner.Query,
		Apply:            runner.Apply,
		CreateDesktops:   runner.CreateDesktops,
		ReadTilingOutput: runner.ReadTilingOutput,
		afterPlace:       afterPlace,
		now:              time.Now,
		sleep:            sleepWithin,
		isAlive:          proc.IsAlive,
		lockPath:         filepath.Join(runner.stateDir, placementLockFileName),
		acquireLock:      lock.AcquireWriteLock,
		windowWait:       defaultWindowWait,
		parentWait:       defaultParentWait,
		parentAbsentWait: defaultParentAbsentWait,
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

func (e transientError) Unwrap() error { return e.error }

// worthRetrying reports whether a later attempt may not meet the failure err.
// A busy script lock is such a failure whichever script run met it, since that run loaded no script.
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
	// placedOn is the desktop in whose grid the window was put and recorded, "" until it is.
	placedOn string
	// applied reports that the window was moved into a desktop's grid, whether or not that was then recorded.
	applied bool
	// created reports that this attempt told KWin to create the desktops the window's place needs.
	created bool
	// lockBudget is what is left of the time the attempt may spend waiting for the lock.
	lockBudget time.Duration
	// parentDeadline bounds every wait for the parent, counted from the first; zero until one starts.
	parentDeadline time.Time
}

// Place records the window of req, places it and remembers where it landed.
// It then calls the flow's afterPlace for a window it did not move into a grid.
// A window moved into one gets no call, since what the call runs may move it off that desktop.
// An apply that fails counts as no move, even if it moved the window before failing.
// A placement that fails because the window did not show or a lock stayed taken is tried again a few times.
// Every way the placement can end leaves the window's entry settled.
// The one exception is an entry a newer window of the worktree has taken.
// Whatever kept the window from being placed is returned for the caller to log, joined with any error of afterPlace;
// the window itself stays open.
// A ctx that ends before afterPlace is started skips it, and one that ends during it reaches it through ctx.
func (f Flow) Place(ctx context.Context, req Request) error {
	run := &flowRun{req: req, placesPath: PlacesPath(req.BoltDir)}
	if err := RecordOpen(run.placesPath, req.Worktree, req.PID, req.Title, f.now()); err != nil {
		logger.Warn("kwinplace: window not recorded", "worktree", req.Worktree, "error", err)
	}
	var warning error
	for attempt := 1; ; attempt++ {
		run.lockBudget, run.created = f.lockWait, false
		warning = f.placeWindow(ctx, run)
		if warning == nil || attempt >= f.placeAttempts || ctx.Err() != nil || !worthRetrying(warning) {
			break
		}
		logger.Info("kwinplace: placement failed, trying again", "worktree", req.Worktree, "attempt", attempt, "reason", warning)
		f.sleep(ctx, f.retryPause)
	}
	if !run.recorded {
		if err := Settle(run.placesPath, req.Worktree, req.PID, run.seenOn, f.now()); err != nil {
			logger.Warn("kwinplace: window's entry not settled", "worktree", req.Worktree, "error", err)
		}
	}
	if ctx.Err() != nil {
		return cmp.Or(warning, ctx.Err())
	}
	if run.placedOn != "" && req.WhenPlaced != nil {
		req.WhenPlaced(run.placedOn)
	}
	if run.applied {
		return warning
	}
	return errors.Join(warning, f.afterPlace(ctx))
}

// placeWindow waits for the window and for its parent's place, then places it under the placement lock.
func (f Flow) placeWindow(ctx context.Context, run *flowRun) error {
	tilingOutput, err := f.ReadTilingOutput(ctx)
	if err != nil {
		return fmt.Errorf("kwinplace: read the tiling screen: %w", err)
	}
	run.tilingOutput = tilingOutput
	snap, err := f.awaitWindow(ctx, run)
	if err != nil {
		return err
	}

	needsAnchor := run.needsAnchor(snap, ReadPlaces(run.placesPath))
	// A wait that gives up moves the bound to its end, so the placement anchors without waiting again.
	for {
		if needsAnchor {
			if run.parentDeadline.IsZero() {
				run.parentDeadline = f.now().Add(f.parentWait)
			}
			logger.Info("kwinplace: waiting for the parent window's place",
				"worktree", run.req.Worktree, "parent", run.req.Parent,
				"until", run.parentDeadline, "absent_wait", f.parentAbsentWait)
			if err := f.awaitParent(ctx, run.placesPath, run.req.Parent, run.parentDeadline); err != nil && ctx.Err() == nil {
				logger.Warn("kwinplace: gave up waiting for the parent window's place",
					"worktree", run.req.Worktree, "parent", run.req.Parent, "reason", err)
				run.parentDeadline = f.now()
			}
		}
		held, err := f.takeLock(ctx, run)
		if err != nil {
			return err
		}
		again, err := f.placeLocked(ctx, run, &needsAnchor)
		if releaseErr := held.Release(); releaseErr != nil {
			logger.Warn("kwinplace: placement lock not released", "path", f.lockPath, "error", releaseErr)
		}
		if !again {
			return err
		}
	}
}

// awaitWindow queries until a snapshot shows the window, and returns that snapshot.
func (f Flow) awaitWindow(ctx context.Context, run *flowRun) (Snapshot, error) {
	// A shared report counts only if it ended after the previous query of this wait, or after the wait began.
	after := f.now()
	deadline := after.Add(f.windowWait)
	for first := true; ; first = false {
		remaining := deadline.Sub(f.now())
		if remaining <= 0 {
			return Snapshot{}, transientError{fmt.Errorf("kwinplace: window %q did not appear in KWin within %s", run.req.Title, f.windowWait)}
		}
		snap, _, err := f.Query(ctx, run.tilingOutput, after, remaining)
		if err != nil {
			return Snapshot{}, err
		}
		run.see(snap)
		if first && !snap.PerDesktopTiling {
			return Snapshot{}, errors.New("kwinplace: window placement is unsupported: KWin does not tile each desktop on its own")
		}
		if _, found := windowIn(snap, run.req.PID, run.req.Title); found {
			return snap, nil
		}
		after = f.now()
		f.sleep(ctx, windowQueryPause)
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
	}
}

// takeLock takes the placement lock within what is left of the run's budget, and charges the wait to it.
func (f Flow) takeLock(ctx context.Context, run *flowRun) (*lock.FileLock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	busy := transientError{fmt.Errorf("kwinplace: placement lock %s not free within %s of waiting", f.lockPath, f.lockWait)}
	if run.lockBudget <= 0 {
		return nil, busy
	}
	started := f.now()
	held, taken, err := acquireWithin(ctx, f.lockPath, run.lockBudget, f.acquireLock)
	run.lockBudget -= f.now().Sub(started)
	if err != nil {
		return nil, fmt.Errorf("kwinplace: placement lock: %w", err)
	}
	if !taken {
		return nil, busy
	}
	return held, nil
}

// placeLocked plans, applies and records the placement from a fresh snapshot, for a caller holding the placement lock.
// It reports true, having placed nothing, when the placement is to run again.
// That is so when the parent's place is not known and there is still time to wait for it.
// Desktops the window's place needs are created and then planned over while the caller still holds the lock,
// so no other placement fills them first.
// needsAnchor is set once the window turns out to need its parent's place.
func (f Flow) placeLocked(ctx context.Context, run *flowRun, needsAnchor *bool) (bool, error) {
	snap, _, err := f.Query(ctx, run.tilingOutput, f.now(), defaultScriptLockWait)
	if err != nil {
		return false, err
	}
	run.see(snap)
	places := ReadPlaces(run.placesPath)
	req := run.req
	if req.Mode == beamsetting.WindowPlacementOff {
		return false, run.record(reportUpdateFrom(snap, run.tilingOutput, ApplyReport{}, places, req, Placement{}, false, f.now()))
	}

	*needsAnchor = *needsAnchor || run.needsAnchor(snap, places)
	anchor, anchorFrom, counted, fallback := snap.CurrentDesktop, "the current desktop", false, false
	if *needsAnchor {
		parentDesktop, known := Anchor(snap, places, req.Parent)
		switch {
		case known && snap.hasDesktop(parentDesktop):
			anchor, anchorFrom = parentDesktop, "the parent's place"
		case !known && (run.parentDeadline.IsZero() || f.now().Before(run.parentDeadline)):
			return true, nil
		default:
			standIn := StandInAnchor(snap, places, req.Parent, req.ParentTitle, req.homeIsCounted)
			anchor, anchorFrom, counted, fallback = standIn.Desktop, standIn.From, standIn.Counted, true
		}
	}
	anchorLabel := snap.desktopLabel(anchor)
	if !*needsAnchor && !req.Prime {
		anchorLabel, anchorFrom = "", "none, the window starts at its home"
	}

	plan := Plan(PlanInput{
		Snapshot:       snap,
		Places:         places,
		OtherHubs:      readOtherPlaces(req.OtherBoltDirs),
		Mode:           req.Mode,
		MinTileWidth:   req.MinTileWidth,
		MinTileHeight:  req.MinTileHeight,
		TilingOutput:   run.tilingOutput,
		Worktree:       req.Worktree,
		PID:            req.PID,
		Title:          req.Title,
		Prime:          req.Prime,
		Anchor:         anchor,
		AnchorCounted:  counted,
		AnchorFallback: fallback,
	})
	logger.Info("kwinplace: planned the window's place",
		"worktree", req.Worktree, "mode", req.Mode, "anchor", anchorLabel, "anchor_from", anchorFrom,
		"target", snap.desktopLabel(plan.Target), "reason", plan.Reason)
	if len(plan.Create) > 0 {
		if run.created {
			return false, fmt.Errorf("kwinplace: window left where it is: KWin did not create the desktops %+v", plan.Create)
		}
		logger.Info("kwinplace: creating the desktops the window's place needs", "worktree", req.Worktree, "desktops", plan.Create)
		if err := f.CreateDesktops(ctx, plan.Create); err != nil {
			return false, err
		}
		run.created = true
		return f.placeLocked(ctx, run, needsAnchor)
	}
	if plan.Target == "" {
		return false, fmt.Errorf("kwinplace: window left where it is: %s", plan.Warning)
	}
	report, err := f.Apply(ctx, ApplyOrder{
		TilingOutput: run.tilingOutput,
		Desktop:      plan.Target,
		Rows:         plan.Grid.Rows,
		Cols:         plan.Grid.Cols,
		Zones:        plan.Zones,
		Moved:        []string{plan.Placed},
	})
	if err != nil {
		return false, err
	}
	run.applied = true
	if err := run.record(reportUpdateFrom(snap, run.tilingOutput, report, places, req, plan, fallback, f.now())); err != nil {
		return false, err
	}
	run.placedOn = plan.Target
	// Windows past a desktop's capacity move on only now, so none takes the room the placed window was planned into.
	f.spillAfterPlacement(ctx, run.tilingOutput, snap, RetileRequest{
		BoltDir:       req.BoltDir,
		OtherBoltDirs: req.OtherBoltDirs,
		MinTileWidth:  req.MinTileWidth,
		MinTileHeight: req.MinTileHeight,
		Mode:          req.ModeOf,
	})
	return false, nil
}

// spillAfterPlacement moves windows past a desktop's capacity on, for a placement that has recorded its window.
// before is the snapshot the placement was planned from.
// The windows are read again only when it shows one to move.
// A failure is logged, since the placement itself has succeeded.
func (f Flow) spillAfterPlacement(ctx context.Context, tilingOutput string, before Snapshot, req RetileRequest) {
	if !overCapacity(before, tilingOutput, req) {
		return
	}
	snap, _, err := f.Query(ctx, tilingOutput, f.now(), defaultScriptLockWait)
	if err != nil {
		logger.Warn("kwinplace: windows past a desktop's capacity not moved", "error", err)
		return
	}
	f.spill(ctx, tilingOutput, snap, req, nil)
}

func (r *flowRun) see(snap Snapshot) {
	window, _ := windowIn(snap, r.req.PID, r.req.Title)
	r.seenOn = desktopOf(window)
}

// needsAnchor reports whether the window's desktop is counted from its parent's.
// That is so only for a window that is placed and is not the prime's own.
// snap must also hold no home desktop of it, and none that creating desktops brings back.
func (r *flowRun) needsAnchor(snap Snapshot, places Places) bool {
	if r.req.Prime || r.req.Mode == beamsetting.WindowPlacementOff {
		return false
	}
	entry := places[r.req.Worktree]
	return snap.homeOf(entry) == "" && !snap.wantsNewHome(entry)
}

func (r *flowRun) record(update ReportUpdate) error {
	if err := RecordReport(r.placesPath, update); err != nil {
		return err
	}
	r.recorded = true
	return nil
}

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
func reportUpdateFrom(snap Snapshot, tilingOutput string, report ApplyReport, places Places, req Request, plan Placement, fallback bool, now time.Time) ReportUpdate {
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
		Fallback:   fallback,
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
