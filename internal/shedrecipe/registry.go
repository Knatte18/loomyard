// registry.go declares the registry of recipe-row engine names and the Lookup and Names functions over it.
// The registry is one map[string]Constructor literal, and it declares every engine name a recipe row can name.
// Lookup and Names are the only two ways a caller reaches it.

package shedrecipe

import (
	"fmt"
	"sort"
)

// registry is the single place every recipe row's engine name is declared.
// It maps each name to the Constructor that builds it.
// The "Implementer" entry delegates to a closed table of implementer engines that no recipe row names.
// BlockGates is the second closed table: the checks a block row's gate is chosen from.
// No registry entry builds them.
//
// Any new entry's coverage is checked in exactly one place:
// the coverage guard in this package's external test package.
//
// init() self-registration was rejected: the entries live in packages this one imports directly.
// Registering them from init would depend on link-time blank imports, an indirection with no benefit here.
var registry = map[string]Constructor{
	enginePreflight:       preflightEntry,
	"ParentAlign":         parentAlignEntry,
	engineDarnWrite:       darnWriteEntry,
	"SamplerSession":      samplerSessionEntry,
	LoomRecordWriteEngine: recordWriteEntry,
	LoomSeedEngine:        recordSeedEntry,
	EngineAheadCheck:      aheadCheckEntry,
	engineDependencyAwait: dependencyAwaitEntry,
	"Finalize":            finalizeEntry,
	"FrictionReflect":     frictionReflectEntry,
	"Implementer":         implementerEntry,
	engineDiscussionWrite: discussionWriteEntry,
	"Describe":            describeEntry,
	"BeamUp":              beamUpEntry,
	"BeamAwait":           beamAwaitEntry,
	"BeamDown":            beamDownEntry,
	EngineBlock:           blockEntry,
	enginePlanWrite:       planWriteEntry,
	enginePartsWrite:      partsWriteEntry,
	"PartsPlanWrite":      partsPlanWriteEntry,
	"Stub":                stubEntry,
	"MultiLLM":            multiLLMEntry,
	"Bouncer":             bouncerEntry,
	"BurlerReview":        burlerReviewEntry,
	"BurlerFix":           burlerFixEntry,
	"HardenFix":           hardenFixEntry,
	"WorktreeCreate":      worktreeCreateEntry,
	"InnerRun":            innerRunEntry,
	"SeedChild":           seedChildEntry,
	"WorktreeTeardown":    worktreeTeardownEntry,
	"Land":                landEntry,
	"Command":             commandEntry,
	"PRReview":            prReviewEntry,
	engineDriftBaseline:   driftBaselineEntry,
	engineDriftExpect:     driftExpectEntry,
	engineDriftAwait:      driftAwaitEntry,
	"DriftVerify":         driftVerifyEntry,
	engineRaddleWrite:     raddleWriteEntry,
	"RaddleFile":          raddleFileEntry,
}

// The registry's engine names that code outside the registry also reads.
const (
	enginePreflight       = "Preflight"
	engineDarnWrite       = "DarnWrite"
	engineDependencyAwait = "DependencyAwait"
	engineDiscussionWrite = "DiscussionWrite"
	enginePlanWrite       = "PlanWrite"
	enginePartsWrite      = "PartsWrite"
	engineDriftBaseline   = "DriftBaseline"
	engineDriftExpect     = "DriftExpect"
	engineDriftAwait      = "DriftAwait"
	engineRaddleWrite     = "RaddleWrite"
)

// EngineAheadCheck is the engine whose row decides whether a run plans ahead of its unlanded dependencies.
const EngineAheadCheck = "AheadCheck"

// LoomRecordEngines are the engines whose row is a loom recipe's record row.
// That row writes the decision record before the build segment.
var LoomRecordEngines = []string{engineDiscussionWrite, LoomRecordWriteEngine}

// LoomRecordWriteEngine is the engine of a loom recipe's Record-Write row.
const LoomRecordWriteEngine = "RecordWrite"

// LoomSeedEngine is the engine whose row is a loom recipe's seed row.
// That row writes a missing decision record from the board entry's stored record, beside or in place of the record row.
const LoomSeedEngine = "RecordSeed"

// LoomBuildEngines are the engines whose row is a loom recipe's build row.
// That row is the one in the build segment that turns the record into the change.
// A beam's BeamAwait row is one: the members' runs make the change while it holds the run.
// A hardener recipe's HardenFix row is one: it sits in the segment ring its Bouncer row gates.
var LoomBuildEngines = []string{"Implementer", "DarnWrite", "BeamAwait", "SamplerSession", "HardenFix"}

// LoomFinalizeEngine is the engine whose row lands a loom recipe's change and ends its on_done path.
const LoomFinalizeEngine = "Finalize"

// Lookup resolves name against the registry, returning its Constructor.
//
// An empty name is an error, not a default.
// No default engine makes sense here: every recipe row must name one explicitly.
func Lookup(name string) (Constructor, error) {
	if name == "" {
		return nil, fmt.Errorf("shedrecipe: engine name must not be empty")
	}
	c, ok := registry[name]
	if !ok {
		return nil, fmt.Errorf("shedrecipe: unknown engine %q", name)
	}
	return c, nil
}

// Names returns every registered engine name, sorted, in a freshly allocated slice each call.
// Mutating the returned slice never affects a later call or the registry itself.
//
// It gives the coverage guard and the future recipe loader a stable enumeration.
// Neither reaches into registry directly.
func Names() []string {
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
