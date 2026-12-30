// shuttle.go declares Shuttle, the seam to run and probe agents.

package shedadapters

import (
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Shuttle is the seam that runs agents and probes for live ones.
type Shuttle interface {
	// EngineNamer names the engine a model choice resolves to, so a prompt is rendered for the engine that runs it.
	shuttleengine.EngineNamer
	// Run starts a fresh agent and waits on it.
	Run(shuttleengine.Spec) (shuttleengine.Result, error)
	// Attach probes for a live, never-terminated run matching the Spec,
	// to be tried before archiving and respawning over such a run.
	// A false bool comes back with a zero Result and a nil error, meaning nothing was found and one should be started.
	// A true bool means a run was found and waited on, and its Result and error (if any) are returned alongside.
	Attach(shuttleengine.Spec) (shuttleengine.Result, bool, error)
	// AttachIfLive probes for a live run matching the Spec and waits on it if found, without removing superseded strands.
	// It starts nothing when no run is found.
	AttachIfLive(shuttleengine.Spec) (shuttleengine.Result, bool, error)
	// RunGated starts a fresh agent and waits on it.
	// Its declared output artifacts are validated by the gate's entries, if any, before the round's report is trusted.
	RunGated(shuttleengine.Spec, shuttleengine.GateSpec) (shuttleengine.Result, error)
	// AttachGated attaches to a live run and gates its declared output artifacts against the gate's entries, if any.
	AttachGated(shuttleengine.Spec, shuttleengine.GateSpec) (shuttleengine.Result, bool, error)
	// EndAgentsUnder leaves no live agent whose output files lie under dir, to be tried before dir is moved.
	// It stops an agent whose run ended and refuses while one's run is under way.
	EndAgentsUnder(dir string) error
}

var _ Shuttle = (*shuttleengine.Runner)(nil)
