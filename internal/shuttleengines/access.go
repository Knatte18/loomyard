// access.go declares Access, the one seam through which a verb takes its reed, runner and engine set.

package shuttleengines

import (
	"errors"
	"os"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// Reed is the reed access a verb takes: the operations a runner needs, and the name-to-GUID resolution a verb needs.
// Both the in-process reed engine and the broker's reed satisfy it.
type Reed interface {
	shuttleengine.ReedOps
	ResolveStrandGUID(name string) (string, error)
}

// AccessSpec holds what a caller builds its reed access from.
type AccessSpec struct {
	// ReedConfig is the reed config the in-process engine runs over.
	ReedConfig reedengine.Config
	// ReedGeometry is the worktree's reed geometry; its anchor and worktree root go to the runner.
	ReedGeometry reedengine.Geometry
	// ShuttleConfig is the shuttle config the runner and the engine set are built over.
	ShuttleConfig shuttleengine.Config
	// Dirs are the config layers the engine set and the keep-warm cap resolve through.
	Dirs configengine.Dirs
	// Worktree is the worktree the engines' launches run in; the zero value tells none.
	Worktree shuttleengine.Worktree
	// Broker dials the broker a tented caller reaches its runs through.
	// It is never called outside a tent.
	Broker func() (shuttleengine.Broker, error)
}

// ReedAccess is what Access answers.
type ReedAccess struct {
	// Runner starts, waits on and stops runs.
	Runner *shuttleengine.Runner
	// Reed answers the strand listing and name resolution.
	Reed Reed
	// Engines is the engine set the runner launches through.
	Engines shuttleengine.EngineSet
	// Engine is the in-process reed engine, and nil inside a tent, where no tmux socket is resolved.
	Engine *reedengine.Engine
}

// Access builds a verb's reed access, choosing once by the tent mark.
// Outside a tent it builds the in-process reed engine and a runner over it, and never calls spec.Broker.
// Inside a tent it dials the broker once and answers a brokered runner and reed over it, with a nil Engine.
// It refuses a tented call whose spec holds no Broker, and returns a dial error as is.
// The mark is an environment variable a process can clear;
// a process that clears it takes the in-process path and fails on the socket grant a tent refuses.
func Access(spec AccessSpec) (ReedAccess, error) {
	engines, err := NewForWorktree(spec.ShuttleConfig, spec.Dirs, spec.Worktree)
	if err != nil {
		return ReedAccess{}, err
	}
	geometry := spec.ReedGeometry
	if !tenting.Inside() {
		engine := reedengine.New(spec.ReedConfig, geometry, EnvScrub())
		runner := shuttleengine.NewRunner(engine, engines, geometry.AnchorPath, geometry.WorktreeRoot, spec.ShuttleConfig)
		return ReedAccess{Runner: runner, Reed: engine, Engines: engines, Engine: engine}, nil
	}
	if spec.Broker == nil {
		return ReedAccess{}, errors.New("shuttleengines: a tented caller must pass a Broker dial in its AccessSpec")
	}
	broker, err := spec.Broker()
	if err != nil {
		return ReedAccess{}, err
	}
	joinCap := KeepWarm(spec.Dirs, os.Getenv(agentname.StrandNameEnv)).Cap
	runner := shuttleengine.NewBrokeredRunner(broker, engines, geometry.AnchorPath, geometry.WorktreeRoot, spec.ShuttleConfig, joinCap)
	return ReedAccess{Runner: runner, Reed: shuttleengine.NewBrokerReed(broker), Engines: engines}, nil
}

// InProcessReed builds the in-process reed engine over cfg and geometry.
// It serves a caller whose reed work no broker request covers.
// Inside a tent it builds nothing and refuses, since a tented process cannot reach reed's tmux server.
// The refusal wraps shuttleengine.ErrNoBrokerRequest and says that what reaches that server.
// It names a host shell, outside the tent, as the way forward.
func InProcessReed(cfg reedengine.Config, geometry reedengine.Geometry, what string) (*reedengine.Engine, error) {
	if tenting.Inside() {
		return nil, shuttleengine.NoBrokerRequest(what + " reaches reed's tmux server")
	}
	return reedengine.New(cfg, geometry, EnvScrub()), nil
}
