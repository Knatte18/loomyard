// barpush.go holds the watchdog's bar push.
// It computes the status bar fields reed draws from tmux options in this process.
// It pushes each one into the hub's server when it changes or may be missing, so a status bar redraw starts no process.

package reedcli

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/slackcli"
)

// The bar push's wake cadence.
// barPushBase is the wait after a wake that changed a field.
// The wait doubles up to barPushCeiling while no field changes.
// barPushFloor is the shortest wait between a wake and the next one that a bar refresh signal asks for.
const (
	barPushBase    = 5 * time.Second
	barPushCeiling = 30 * time.Second
	barPushFloor   = time.Second
)

// barPushTiming carries the bar push's cadence as data, so a test drives the loop with its own waits.
type barPushTiming struct {
	Base, Ceiling, Floor time.Duration
}

// barPushDefaultTiming returns the bar push's production cadence.
func barPushDefaultTiming() barPushTiming {
	return barPushTiming{Base: barPushBase, Ceiling: barPushCeiling, Floor: barPushFloor}
}

// barSources computes the text of each field the bar push sets.
type barSources struct {
	// sync returns the sync field of the hub at hubPath at now.
	sync func(hubPath string, now time.Time) string
	// farm returns the farm field of the hub at hubPath at now.
	farm func(hubPath string, now time.Time) string
	// tenting returns the tenting state line of the hub at hubPath, empty when it cannot be read.
	tenting func(hubPath string) string
	// slack returns the Slack state line of a session whose orch runs in the worktree at orchDir.
	// An empty orchDir is a session with no orch.
	slack func(orchDir string) string
	// autonomy returns the autonomy word of the orch that runs in the worktree at orchDir, empty for no orch.
	autonomy func(orchDir string) string
}

// productionBarSources returns the sources that read the hub's own records.
func productionBarSources() barSources {
	return barSources{sync: fabriccli.SyncStatusLine, farm: gatecli.FarmBarLine, tenting: tentingStateLine, slack: slackcli.BarLine, autonomy: autonomyStateLine}
}

// tentingStateWords maps each tenting state to the word of the tenting state line that draws it.
var tentingStateWords = map[shuttleengine.TentingState]string{
	shuttleengine.TentingOn:            reedengine.TentingButtonOn,
	shuttleengine.TentingShim:          reedengine.TentingButtonShim,
	shuttleengine.TentingOff:           reedengine.TentingButtonOff,
	shuttleengine.TentingNotApplicable: reedengine.TentingNotApplicableWord,
}

// tentingStateLine returns the word of the tenting state the shuttle config of the hub at hubPath resolves to.
// The config is the prime's, since the tenting switch is hub-wide.
// It returns the empty line, which draws no tenting switch, when the prime or its config cannot be read.
// That failure is logged at Debug, since the bar is display only.
func tentingStateLine(hubPath string) string {
	bolt, err := lymcwd.ResolveWorktree(fabriclayout.BoltDir(hubPath))
	var prime *lymcwd.Location
	if err == nil {
		prime, err = hubgeom.PrimeWithoutGit(bolt)
	}
	var config shuttleengine.Config
	if err == nil {
		config, err = shuttleengine.LoadConfig(fabricengine.ConfigDirs(prime), shuttleengine.ConfigSpec().Name)
	}
	if err != nil {
		logger.Debug("reed: the hub's tenting state cannot be read, so the bar shows no tenting switch", "hub", hubPath, "err", err)
		return ""
	}
	return tentingStateWords[config.TentingState()]
}

// autonomyButtonWords maps each beam.autonomy level to the word of the autonomy state line that lights its button.
var autonomyButtonWords = map[dobbyengine.AutonomyLevel]string{
	dobbyengine.AutonomyOff:   reedengine.AutonomyButtonOff,
	dobbyengine.AutonomyHalts: reedengine.AutonomyButtonHalts,
	dobbyengine.AutonomyFull:  reedengine.AutonomyButtonFull,
}

// autonomyStateLine returns the word of the beam.autonomy level of the orch that runs in the worktree at orchDir.
// It returns the empty line, which draws no autonomy button, for an empty orchDir or a directory that is no worktree.
// It does the same for a level that cannot be read.
func autonomyStateLine(orchDir string) string {
	if orchDir == "" {
		return ""
	}
	location, err := lymcwd.ResolveWorktree(orchDir)
	if err != nil {
		return ""
	}
	level, read := hubgeom.AutonomyQuietly(location, location.WorktreeName)
	if !read {
		return ""
	}
	return autonomyButtonWords[level]
}

// barRoster is the set of sessions whose fields the bar push computes, each with the directory of its orch.
// The directory is empty for a session with no orch, a task's.
// The discovery loop writes it and the bar push reads it; it is safe for concurrent use.
type barRoster struct {
	mu       sync.Mutex
	orchDirs map[string]string
	// entries numbers each session's latest entry, so a reader sees one that left and entered again between two reads.
	entries map[string]int
	entryNo int
	// entered holds a token while an entry is newer than the last snapshot.
	entered chan struct{}
}

// newBarRoster returns an empty roster.
func newBarRoster() *barRoster {
	return &barRoster{orchDirs: map[string]string{}, entries: map[string]int{}, entered: make(chan struct{}, 1)}
}

// enter adds session, whose orch runs in orchDir, or replaces its entry.
func (r *barRoster) enter(session, orchDir string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.orchDirs[session] = orchDir
	r.entryNo++
	r.entries[session] = r.entryNo
	select {
	case r.entered <- struct{}{}:
	default:
	}
}

// leave removes session.
func (r *barRoster) leave(session string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.orchDirs, session)
	delete(r.entries, session)
}

// snapshot returns copies of the roster: each session's name mapped to its orch's directory, and to its entry's number.
// It takes the pending token of entered, since the copies hold every entry made so far.
func (r *barRoster) snapshot() (orchDirs map[string]string, entries map[string]int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-r.entered:
	default:
	}
	return maps.Clone(r.orchDirs), maps.Clone(r.entries)
}

// composeBarState computes the bar's fields of the hub at hub at now from sources.
// They are the sync and farm fields, the tenting line,
// and each session's Slack and autonomy lines from the orch directory sessions maps it to.
func composeBarState(hub string, now time.Time, sessions map[string]string, sources barSources) reedengine.BarState {
	state := reedengine.BarState{Sync: sources.sync(hub, now), Farm: sources.farm(hub, now), Tenting: sources.tenting(hub), Sessions: make(map[string]reedengine.SessionBarState, len(sessions))}
	for name, orchDir := range sessions {
		state.Sessions[name] = reedengine.SessionBarState{Slack: sources.slack(orchDir), Autonomy: sources.autonomy(orchDir)}
	}
	return state
}

// sameBarState reports whether a and b hold the same fields.
func sameBarState(a, b reedengine.BarState) bool {
	return a.Sync == b.Sync && a.Farm == b.Farm && a.Tenting == b.Tenting && maps.Equal(a.Sessions, b.Sessions)
}

// barPusher is what the bar push runs on besides its hub and roster.
type barPusher struct {
	sources barSources
	// push sets the fields of next that differ from pushed on the hub's server.
	// It returns the state the server then holds; a nil pushed knows no field.
	push   func(pushed *reedengine.BarState, next reedengine.BarState) reedengine.BarState
	timing barPushTiming
	// open opens the file-event source the push wakes on for the bar refresh and discover signals.
	open reedengine.FileWatchOpener
	// now reads the clock the sync field and the signal floor are measured on.
	now func() time.Time
}

// runBarPush computes the bar's fields of the hub at hub for the sessions roster holds and pushes what changed.
// It runs until ctx is done.
// It runs at once, then waits pusher.timing.Base after a run that changed a field.
// The wait doubles up to pusher.timing.Ceiling while runs change none.
// A session joining the roster returns the wait to the base and runs again.
// So does a write of the hub's bar refresh or discover signal.
// That run comes no sooner than pusher.timing.Floor after the previous one.
// A session booted afresh holds none of the options pushed to its name before, so those are forgotten:
// every field after a discover signal, which a cold boot writes, and one session's after it entered the roster again.
// A signal watch that cannot be opened or closes is logged once at Warn.
// The push then runs on its cadence and the roster's entries alone.
func runBarPush(ctx context.Context, hub string, roster *barRoster, pusher barPusher) {
	events, closeWatch, err := pusher.open(fabriclayout.HubScratchDir(hub), reedengine.BarSignalFileName, reedengine.DiscoverSignalFileName)
	if err != nil {
		logger.Warn("reed: watchdog could not watch the bar's signals, pushing the bar on its own cadence alone", "hub", hub, "err", err)
	} else {
		defer closeWatch()
	}

	var pushed *reedengine.BarState
	var computed reedengine.BarState
	var entries map[string]int
	var lastRun time.Time
	cadence := pusher.timing.Base
	timer := time.NewTimer(0)
	defer timer.Stop()
	wakeSoon := func() {
		cadence = pusher.timing.Base
		timer.Reset(max(pusher.timing.Floor-pusher.now().Sub(lastRun), 0))
	}
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				events = nil
				logger.Warn("reed: watchdog's bar signal watch closed, pushing the bar on its own cadence alone", "hub", hub)
				continue
			}
			if event.Name == reedengine.DiscoverSignalFileName {
				// The discovery loop removes the file as it consumes it, which tells of no boot.
				if event.Op == "remove" {
					continue
				}
				pushed = nil
			}
			wakeSoon()
			continue
		case <-roster.entered:
			wakeSoon()
			continue
		case <-timer.C:
		}

		lastRun = pusher.now()
		sessions, nextEntries := roster.snapshot()
		next := composeBarState(hub, lastRun, sessions, pusher.sources)
		changed := pushed == nil || !sameBarState(computed, next)
		if pushed != nil {
			// A clone, since the pushed state may share its map with the computed one.
			pushed.Sessions = maps.Clone(pushed.Sessions)
			maps.DeleteFunc(pushed.Sessions, func(name string, _ reedengine.SessionBarState) bool {
				return entries[name] != nextEntries[name]
			})
		}
		held := pusher.push(pushed, next)
		pushed, computed, entries = &held, next, nextEntries
		cadence = reedengine.NextWakeCadence(cadence, pusher.timing.Base, pusher.timing.Ceiling, changed)
		timer.Reset(cadence)
	}
}
