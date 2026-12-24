// driverspec.go composes the shuttleengine.Spec that the loom driver session launches from.
// It is pure.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// driverRole is the agent-name role that the driver spawn carries.
const driverRole = "driver"

// driverSpec composes the shuttleengine.Spec that the loom driver session launches from.
// It takes the composed prompt and the engine it was rendered for.
// It also takes the composed report path and the resolved driver-role model choice.
//
// Timeout and KeepPane stay zero, a statement about this path rather than a retention choice.
// A zero Timeout defaults to shuttle.run_timeout_min and, on this path, bounds only the startup step.
// The startup window is shuttle.startup_timeout_s.
// The session is never waited on to completion, so no other timeout covers it.
// KeepPane is read only when the session is waited on, so zero says nothing about pane retention.
func driverSpec(prompt, promptEngine, reportPath string, choice shuttleengine.ModelChoice) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: promptEngine,
		ConfigRole:   agentconfig.RoleDriver,
		// The driver run has exactly one output file.
		OutputFiles: []string{reportPath},
		// The resolved engine, model, effort and version, never a raw config alias:
		// only resolved values mean anything to the engine that reads them.
		ModelChoice: choice,
		// The add of the strand and its lookup must agree on one byte-stable role:
		// an add has no upsert, and refuses an explicit role already held rather than renumbering it.
		NameOverride: driverStrandDisplayName,
		// The session runs unattended, so it skips permission prompts and denies operator prompts.
		Interactive: false,
		// At an error or interrupted stop the driver forks one of itself to read the traces and repair,
		// which keeps the traces out of its own context.
		// The claude engine permits fork subagents and denies every other type.
		ForkSubagents: true,
		// The driver runs its loop and arbiter as background jobs and wakes on them.
		Requires: []shuttleengine.Requirement{shuttleengine.RequirementBackgroundWake},
		// The run directory records the role, which tells a driver run apart from a producer round.
		Role: driverRole,
		// The driver drives the whole run.
		Segment: segmentcolor.Coordinator,
		// A driver is not one round of anything, and it is top-level.
		Round:  "",
		Parent: "",
		Display: render.Display{
			// The operator attaches to this session to watch a run that may last hours, so it is never hidden:
			// a hidden pane would leave only the log file to read.
			Anchor: render.AnchorOwnWindow,
			// The flag is persisted on the strand and re-evaluated on every later add,
			// so true would take focus back on each agent pane the run spawns.
			Focus: false,
		},
	}
}
