package loomcli

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDriverSpec pins driverSpec's whole output: every field the driver launch sets and the zero value of every other.
// The name override is the exact constant the next bootstrap's lookup uses.
// The session is unattended, forks itself once at a failure stop, and wakes on its background loop and arbiter jobs.
// Its pane gets a window of its own and never takes focus back on a later add.
//
//testtiming:keep pins every field of the driver launch spec: prompt, the empty skill list, the report as its single output file, the resolved model, effort and version, the name override, role, display anchor and the zero-valued fields; it names Spec.Skills, so the skills-in-one-turn task owns it, and its covering test runs the spec without asserting the fields
func TestDriverSpec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	reportPath := "/hub/wt/.lym/shed/wt/drive-report-20260920-120000-cafe.md"
	choice := shuttleengine.ModelChoice{Engine: "b", Model: "claude-resolved-model-id", Effort: "high", Version: "v9"}

	got := driverSpec("drive the run", "b", reportPath, choice)

	want := shuttleengine.Spec{
		Prompt:        "drive the run",
		PromptEngine:  "b",
		ConfigRole:    agentconfig.RoleDriver,
		OutputFiles:   []string{reportPath},
		ModelChoice:   choice,
		NameOverride:  driverStrandDisplayName,
		ForkSubagents: true,
		Requires:      []shuttleengine.Requirement{shuttleengine.RequirementBackgroundWake},
		Role:          "driver",
		Segment:       segmentcolor.Coordinator,
		Display:       render.Display{Anchor: render.AnchorOwnWindow},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("driverSpec() = %+v; want %+v", got, want)
	}
}
