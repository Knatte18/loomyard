// dobbyviewreader.go builds the view of the dobby of one worktree, as a reader outside its process sees it.

package battencli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// DobbyViewReader reads the View of the dobby of one worktree from outside its process, keeping the parents it resolved across reads.
// It is not safe for concurrent use.
type DobbyViewReader struct {
	prime       *lymcwd.Location
	geom        dobbyengine.Geometry
	dirs        configengine.Dirs
	pauseRecord string
	parents     *DobbyParents
	// ignoreListing makes every read build the listing from the run files, live dobby or not.
	ignoreListing bool
}

// IgnoreSavedListing makes every later Read build the run listing from the run files, live dobby or not.
// Timing or debugging the run listing needs it, since a drawn record reads no run.
func (r *DobbyViewReader) IgnoreSavedListing() {
	r.ignoreListing = true
}

// NewDobbyViewReader returns the reader of the dobby of the worktree named worktree, in the hub of prime.
func NewDobbyViewReader(prime *lymcwd.Location, worktree string) (*DobbyViewReader, error) {
	geom, err := hubgeom.DobbyGeometry(prime, worktree)
	if err != nil {
		return nil, err
	}
	location, err := lymcwd.ResolveWorktree(geom.WorktreeRoot)
	if err != nil {
		return nil, err
	}
	pause, err := hubgeom.PauseGeometry(prime)
	if err != nil {
		return nil, err
	}
	return &DobbyViewReader{
		prime:       prime,
		geom:        geom,
		dirs:        fabricengine.ConfigDirs(location),
		pauseRecord: pause.RecordPath,
		parents:     NewDobbyParents(prime),
	}, nil
}

// Label returns the name the dobby's lines carry: dobbyengine.PrimeLabel for the prime, else the beam's slug.
func (r *DobbyViewReader) Label() string {
	if r.geom.Slug == "" {
		return dobbyengine.PrimeLabel
	}
	return r.geom.Slug
}

// Read builds the dobby's View at now from its liveness, state record, beam.yaml, runs, board and pause record.
// The view names whether its runs were built from the run files or drawn from the dobby's saved listing record.
// A view drawn from the record also names the record's write time, when the record carries one.
// The view also carries beam.hub_max_runs and counts it against the runs the hub's other dobbies drive.
// When those do not read, the view omits the hub cap and shows each task awaiting a turn as held on it, with one Warn.
// It writes nothing and acts on no run;
// it takes the dobby's lock and each driver lock for an instant to learn whether it is held.
func (r *DobbyViewReader) Read(now time.Time) (dobbyengine.View, error) {
	r.parents.ForgetBoardAnswers()
	runs, err := r.readRuns(now)
	if err != nil {
		return dobbyengine.View{}, err
	}
	board, err := r.readBoard()
	if err != nil {
		return dobbyengine.View{}, err
	}
	pauses, err := pauserecord.Read(r.pauseRecord)
	if err != nil {
		return dobbyengine.View{}, fmt.Errorf("read the pause record: %w", err)
	}
	return r.viewOf(runs, board, pauses, now), nil
}

// dobbyRunsRead is one read of a dobby and its runs.
type dobbyRunsRead struct {
	alive  bool
	record dobbyengine.State
	runs   []dobbyengine.RunView
	// from tells whether the runs were drawn from the saved listing record or built from the run files.
	from string
	// listedAt is when the saved listing record was written, zero when unknown or when the runs were built.
	listedAt time.Time
}

// readRuns reads the dobby's liveness, state record and runs at now.
func (r *DobbyViewReader) readRuns(now time.Time) (dobbyRunsRead, error) {
	alive, err := dobbyengine.Live(r.geom)
	if err != nil {
		return dobbyRunsRead{}, fmt.Errorf("read whether the dobby is live: %w", err)
	}
	record, _, err := dobbyengine.ReadState(r.geom.StatePath)
	if err != nil {
		return dobbyRunsRead{}, fmt.Errorf("read the dobby's state record: %w", err)
	}
	runs, saved, err := r.runs(alive, record)
	if err != nil {
		return dobbyRunsRead{}, fmt.Errorf("list the runs: %w", err)
	}
	read := dobbyRunsRead{alive: alive, record: record, runs: runs, from: dobbyengine.RunsFromBuilt}
	if saved == nil {
		logger.Debug("battencli: the dobby's runs are listed from the run files", "dobby", r.Label())
		return read, nil
	}
	read.from, read.listedAt = dobbyengine.RunsFromSaved, saved.WrittenAt
	if read.listedAt.IsZero() {
		logger.Debug("battencli: the dobby's runs are drawn from its saved listing record, which carries no write time, and no run is read",
			"dobby", r.Label())
	} else {
		logger.Debug("battencli: the dobby's runs are drawn from its saved listing record, and no run is read",
			"dobby", r.Label(), "written_at", read.listedAt, "age", now.Sub(read.listedAt).Round(time.Second))
	}
	return read, nil
}

// dobbyBoardRead is one read of a dobby's config, its board and the runs of the hub's other dobbies.
type dobbyBoardRead struct {
	config dobbyengine.Config
	tasks  []dobbyengine.TaskView
	// hub is nil when the runs in flight across the hub do not read.
	hub *dobbyengine.HubSlots
}

// readBoard reads the dobby's config, its board and the runs of the hub's other dobbies.
func (r *DobbyViewReader) readBoard() (dobbyBoardRead, error) {
	r.parents.ForgetChangedOrigins()
	cfg, err := dobbyengine.LoadConfig(r.dirs)
	if err != nil {
		return dobbyBoardRead{}, fmt.Errorf("load beam.yaml: %w", err)
	}
	tasks, err := DobbyTasks(r.prime, r.geom.BoardDir, r.parents)
	if err != nil {
		return dobbyBoardRead{}, fmt.Errorf("read the board: %w", err)
	}
	read := dobbyBoardRead{config: cfg, tasks: tasks}
	hub, err := HubSlots(r.prime, r.geom, r.parents)
	if err != nil {
		logger.Warn("battencli: the runs in flight across the hub are unreadable and the view omits the hub cap", "dobby", r.Label(), "error", err)
		return read, nil
	}
	read.hub = &hub
	return read, nil
}

// viewOf builds the View at now from what was read, reading nothing itself.
func (r *DobbyViewReader) viewOf(runs dobbyRunsRead, board dobbyBoardRead, pauses pauserecord.Record, now time.Time) dobbyengine.View {
	return dobbyengine.BuildView(dobbyengine.ViewInput{
		RunsFrom:     runs.from,
		RunsListedAt: runs.listedAt,
		Worktree:     r.geom.WorktreeName,
		Project:      r.geom.Slug,
		Alive:        runs.alive,
		Config:       board.config,
		Hub:          board.hub,
		HubUnread:    board.hub == nil,
		Record:       runs.record,
		Runs:         runs.runs,
		Tasks:        board.tasks,
		Covers:       func(slug string) bool { return pauses.CoverageOf(slug, now).Covered },
		Now:          now,
	})
}

// runs returns the RunView of every run the dobby drives.
// alive reports whether the dobby is live, and record is the dobby's state record, which names its process.
// A live dobby's runs are those its listing record holds when the process record names wrote that record.
// Their DriverLockHeld and DriverLockUnread are current, and everything else about them is as the record holds it.
// Every other dobby's runs are read from their files without acting on any.
// That covers a dobby that is not live and a listing record that is absent, undecodable or written by another process.
// It also covers every read of a reader told to ignore the record.
// The returned listing is the record the runs were drawn from, nil for runs read from their files.
func (r *DobbyViewReader) runs(alive bool, record dobbyengine.State) ([]dobbyengine.RunView, *dobbyengine.Listing, error) {
	var listing dobbyengine.Listing
	found := false
	if alive && !r.ignoreListing {
		var err error
		listing, found, err = dobbyengine.ReadListing(r.geom.ListingPath)
		if err != nil {
			return nil, nil, fmt.Errorf("read the dobby's listing record: %w", err)
		}
	}
	if listingCurrent(alive, r.ignoreListing, found, listing.PID, record.PID, listing.StartTicks, record.StartTicks) {
		listed := listing.Runs
		for i := range listed {
			held, err := lock.Held(shedrun.DriverLock(r.prime, listed[i].Slug))
			if err != nil {
				return nil, nil, fmt.Errorf("read the driver lock of %s: %w", listed[i].Slug, err)
			}
			listed[i].DriverLockHeld, listed[i].DriverLockUnread = held, false
		}
		return listed, &listing, nil
	}
	r.parents.ForgetChangedOrigins()
	runs, err := readDobbyRuns(r.prime, r.geom, r.parents, r.pauseRecord)
	return runs, nil, err
}
