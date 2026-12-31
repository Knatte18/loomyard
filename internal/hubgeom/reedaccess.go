// reedaccess.go builds the reed engine of a worktree's session, and the shuttle runner with its engine set over it.

package hubgeom

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// ReedAccess is a verb's access to the reed session of one worktree and to the runs over it.
type ReedAccess struct {
	// Runner starts, waits on and stops runs.
	Runner *shuttleengine.Runner
	// Reed is the reed engine the runner's strands live in.
	Reed *reedengine.Engine
	// Engines is the engine set the runner launches through.
	Engines shuttleengine.EngineSet
	// ShuttleConfig is the worktree's shuttle config, which the runner and the engine set follow.
	ShuttleConfig shuttleengine.Config
	// ReedGeometry is the worktree's reed geometry.
	ReedGeometry reedengine.Geometry
}

// ReedEngine returns the reed engine of the session of the worktree at l, under that worktree's own reed config.
// It also returns the geometry the engine runs over.
func ReedEngine(l *lymcwd.Location) (*reedengine.Engine, reedengine.Geometry, error) {
	config, err := reedengine.LoadConfig(fabricengine.ConfigDirs(l), "reed")
	if err != nil {
		return nil, reedengine.Geometry{}, err
	}
	geometry, err := ReedGeometry(l)
	if err != nil {
		return nil, reedengine.Geometry{}, err
	}
	reed := reedengine.New(config, geometry, shuttleengines.EnvScrub())
	reed.SetReplayCheck(PairCheck(l))
	return reed, geometry, nil
}

// NewRunner returns the shuttle runner of the worktree at l over reed, whose geometry is geometry, and engines.
// It starts the agents of a run in tents as the hub's switch says.
func NewRunner(l *lymcwd.Location, reed *reedengine.Engine, geometry reedengine.Geometry, engines shuttleengine.EngineSet, config shuttleengine.Config) *shuttleengine.Runner {
	runner := shuttleengine.NewRunner(reed, engines, geometry.AnchorPath, geometry.WorktreeRoot, config)
	runner.SetTents(NewAgentTents(l))
	return runner
}

// NewReedAccess returns the reed access of the worktree at l, under that worktree's own configs.
// told is the worktree the engines' launches are told they run in; the zero value tells them none.
// The runner is told no pause, so it reads every target as covered by none.
func NewReedAccess(l *lymcwd.Location, told shuttleengine.Worktree) (ReedAccess, error) {
	reed, geometry, err := ReedEngine(l)
	if err != nil {
		return ReedAccess{}, err
	}
	dirs := fabricengine.ConfigDirs(l)
	config, err := shuttleengine.LoadConfig(dirs, "shuttle")
	if err != nil {
		return ReedAccess{}, err
	}
	engines, err := shuttleengines.NewForWorktree(config, dirs, told)
	if err != nil {
		return ReedAccess{}, err
	}
	return ReedAccess{
		Runner:        NewRunner(l, reed, geometry, engines, config),
		Reed:          reed,
		Engines:       engines,
		ShuttleConfig: config,
		ReedGeometry:  geometry,
	}, nil
}

// NewPausingReedAccess returns the reed access of the worktree at l, whose runner heeds the hub's pauses of l's pair.
// The engines' launches are told that they run in l.
func NewPausingReedAccess(l *lymcwd.Location) (ReedAccess, error) {
	access, err := NewReedAccess(l, EngineWorktree(l))
	if err != nil {
		return ReedAccess{}, err
	}
	pause, err := PauseGeometry(l)
	if err != nil {
		return ReedAccess{}, err
	}
	access.Runner.SetPause(pause)
	return access, nil
}
