// deps.go declares Shuttle, the seam a reflection session runs through, and Deps, whose every value the caller tells.
// It also names the statuses a reflection reports.

package frictionengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Shuttle is the seam a reflection session runs through.
// Run spawns the reflection agent, and Attach finds one that a killed driving process left alive.
type Shuttle interface {
	shuttleengine.EngineNamer
	Run(shuttleengine.Spec) (shuttleengine.Result, error)
	Attach(shuttleengine.Spec) (shuttleengine.Result, bool, error)
}

var _ Shuttle = (*shuttleengine.Runner)(nil)

// Deps carries every value a reflection session's spec needs.
// The caller tells all of them, and this package derives none.
type Deps struct {
	// Shuttle is the seam the reflection agent runs through; its engine choice picks the prompt's engine.
	// Told by the caller.
	Shuttle Shuttle
	// FrictionDir is the absolute friction directory the notes sit in, named in the prompt.
	// Told by the caller.
	FrictionDir string
	// StencilsDir is the absolute directory the reflection prompt is read from. Told by the caller.
	StencilsDir string
	// ParentName is the name of the session the reflection agent escalates to, rendered into its parent directive.
	// Told by the caller; empty renders the no-parent variant.
	ParentName string
	// RowName is the recipe row the reflection agent serves, recorded as the session's kind.
	// Told by the caller; empty records the session's role instead.
	RowName string
	// FrictionSpec is the model-spec string (see internal/modelspec) that selects the reflection agent's model.
	// Told by the caller.
	FrictionSpec string
	// Registry resolves FrictionSpec's alias, when it is one, to a concrete model.
	// Told by the caller.
	Registry modelspec.Registry
	// TaskSlug names the task the notes came from.
	// The reflection agent writes it into each issue's provenance line.
	// Told by the caller.
	TaskSlug string
	// Timeout bounds the reflection session's run.
	// Zero defers to shuttle.run_timeout_min.
	// Told by the caller.
	Timeout time.Duration
}

// The three statuses a reflection reports.
// There is no "filed" status: nothing in Go parses the agent's report file,
// so this package cannot tell whether an issue was created.
const (
	// StatusSkipped reports that no reflection agent was spawned.
	StatusSkipped = "skipped"
	// StatusReflected reports that a reflection agent ran to completion.
	StatusReflected = "reflected"
	// StatusFailed reports a reflection that did not complete.
	StatusFailed = "failed"
)
