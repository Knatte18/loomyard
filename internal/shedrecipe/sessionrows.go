// sessionrows.go tells, per row engine, whether a run's start passes the row with no agent session.
// It also names the setting holding the model of the session a writer row launches.

package shedrecipe

import (
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// sessionModelKeys maps each engine of a one-writer-session row to the setting holding that session's model-spec.
var sessionModelKeys = map[string]shuttleengine.ModelKey{
	engineDarnWrite:       darnengine.WriterModel,
	engineDiscussionWrite: loomengine.DiscussionModel,
	engineGoalApproval:    loomengine.DiscussionModel,
	enginePlanWrite:       loomengine.PlanModel,
	enginePartsWrite:      loomengine.PartsModel,
	engineRaddleWrite:     loomengine.RaddleModel,
	engineDriftExpect:     driftengine.ExpectModel,
}

// sessionlessStartEngines holds the engines whose row a run's start passes with no agent session.
// An AheadCheck row passes so only for a run with no unlanded dependency, since with one it may launch a check session.
var sessionlessStartEngines = map[string]bool{
	enginePreflight:       true,
	LoomRecordWriteEngine: true,
	LoomSeedEngine:        true,
	EngineAheadCheck:      true,
	engineDependencyAwait: true,
	engineDriftBaseline:   true,
	engineDriftAwait:      true,
}

// SessionModelKey returns the setting holding the model-spec of the one session a row of engine launches.
// It reports false for an engine whose row launches no such single writer session.
func SessionModelKey(engine string) (shuttleengine.ModelKey, bool) {
	key, ok := sessionModelKeys[engine]
	return key, ok
}

// StartsWithoutSession reports whether a run's start passes a row of engine with no agent session.
// For the AheadCheck engine the answer holds only for a run with no unlanded dependency.
func StartsWithoutSession(engine string) bool {
	return sessionlessStartEngines[engine]
}
