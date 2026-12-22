// access.go declares Access, the one seam through which a verb takes its reed, runner and engine set.

package shuttleengines

import (
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// AccessSpec holds what a caller builds its reed access from.
type AccessSpec struct {
	// ReedConfig is the reed config the reed engine runs over.
	ReedConfig reedengine.Config
	// ReedGeometry is the worktree's reed geometry; its anchor and worktree root go to the runner.
	ReedGeometry reedengine.Geometry
	// ShuttleConfig is the shuttle config the runner and the engine set are built over.
	ShuttleConfig shuttleengine.Config
	// Dirs are the config layers the engine set resolves through.
	Dirs configengine.Dirs
	// Worktree is the worktree the engines' launches run in; the zero value tells none.
	Worktree shuttleengine.Worktree
}

// ReedAccess is a verb's access to reed and to the runs over it.
type ReedAccess struct {
	// Runner starts, waits on and stops runs.
	Runner *shuttleengine.Runner
	// Reed is the reed engine the runner's strands live in.
	Reed *reedengine.Engine
	// Engines is the engine set the runner launches through.
	Engines shuttleengine.EngineSet
}

// Access builds a verb's reed access: the reed engine, the engine set and a runner over both.
func Access(spec AccessSpec) (ReedAccess, error) {
	engines, err := NewForWorktree(spec.ShuttleConfig, spec.Dirs, spec.Worktree)
	if err != nil {
		return ReedAccess{}, err
	}
	geometry := spec.ReedGeometry
	reed := reedengine.New(spec.ReedConfig, geometry, EnvScrub())
	runner := shuttleengine.NewRunner(reed, engines, geometry.AnchorPath, geometry.WorktreeRoot, spec.ShuttleConfig)
	return ReedAccess{Runner: runner, Reed: reed, Engines: engines}, nil
}
