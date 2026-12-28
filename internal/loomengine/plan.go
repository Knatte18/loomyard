// plan.go builds the seat table of the Plan-Write row, whose one lead seat writes the plan.
// It is a pure builder: it does not stat the decision record,
// does not stat or create `_lym/plan/`, and does not spawn anything.

package loomengine

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/twilldirective"
)

// planRole is the agent-name role this module's Plan-Write spawn carries.
const planRole = "plan"

// planStencil is the stencil that opens the Plan-Write lead seat.
const planStencil = "loom-template-plan"

// planSelfCheckStencil and planSelfCheckGatedStencil are the fragments that fill the plan template's self-check step.
// The first serves a writer that runs the validator itself;
// the second serves one whose gate has a cold fixer.
const (
	planSelfCheckStencil      = "loom-fragment-self-check-plan"
	planSelfCheckGatedStencil = "loom-fragment-self-check-plan-gated"
)

// planAheadStencil is the fragment that names the snapshot directories in the plan template's ahead_snapshots marker.
const planAheadStencil = "loom-fragment-plan-ahead"

// PlanTable builds the seatengine.Table of one Plan-Write run.
// The lead writes the plan directory's cards and, last, its overview.
// The plan is one `NN-<card-slug>.md` per card plus `00-overview.md`, which is the run's done-sentinel
// and has `approved: false` in its frontmatter;
// the format is in contracts/specs/loom-plan-spec.md.
// The decision record is the plan's design input,
// and the relevant list, when present, is a head start on the code, never scope.
// The lead reads nothing else from `_lym/discussion/`, never the support log, and never the board.
// When cfg.Plan.Lenses is set, only the lead is authorized to spawn fork subagents,
// and the lead carries the twill lens review directive, whose fan is resolved through lenses.yaml under dirs;
// otherwise the prompt keeps its bytes.
// With cfg.Plan.Lenses set, the lead records the lens review in the plan directory's lens-review.md.
// specsDir is told, never derived: this package is bound by the Told-Geometry Invariant.
// stencilsDir holds the seat's opening stencil.
// gateTiers is the hub's rendered tier and gate-list lines;
// it is "none" when the hub declares neither a tier nor a language.
// It fills the prompt's gate_tiers marker verbatim.
// cfg.SubagentModel names the model of the fresh subagents the lead's prompt tells it to hand lookups to.
// The table carries no gate, which is left to be set on the returned table.
// A friction directive that cannot be rendered is left empty, and the failure is logged.
// fixerOn reports that a cold fixer clears the row's plan gate,
// so the prompt tells the writer to run no validator and the twill directive asks for none;
// false keeps the writer's own validator run.
// aheadSnapshots are the snapshot directories of the dependencies the run plans ahead of:
// the prompt names them as design context, never scope, and none renders nothing.
func PlanTable(layout *lymcwd.Location, dirs configengine.Dirs, stencilsDir, specsDir string, cfg Config, reg modelspec.Registry, gateTiers string, fixerOn bool, aheadSnapshots []string) (seatengine.Table, error) {
	choice, err := shuttleengine.ResolveModelChoice(cfg.Plan.Model, reg)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("loom: PlanTable: plan role model-spec: %w", err)
	}

	declaredChanges, err := discussionparser.DeclaredPatternChanges(DiscussionDecisionRecord(layout))
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("loom: PlanTable: %w re-step the row with %q", err, "lym loom start")
	}
	patternDirective, err := pattern.Directive(layout.AnchorPath(), layout.WorktreePath(), stencilsDir, pattern.RoleImplementer, declaredChanges)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("loom: PlanTable: %w", err)
	}

	var frictionDir string
	if cfg.Friction.Model != "" {
		frictionDir = LoomFrictionDir(layout)
	}
	frictionDirective, err := friction.Directive(friction.NotePath(frictionDir, "Plan-Write"), stencilsDir, friction.RoleImplementer)
	if err != nil {
		// A friction directive is optional bookkeeping, so a stencil read failure here must never fail the Plan-Write spawn.
		logger.Warn("loom: friction directive failed, continuing without one", "role", "plan-write", "stencil", planStencil, "error", err)
		frictionDirective = ""
	}

	selfCheck, err := selfCheckBlock(stencilsDir, fixerOn, planSelfCheckStencil, planSelfCheckGatedStencil)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("loom: PlanTable: self-check step: %w", err)
	}
	aheadBlock, err := aheadSnapshotsBlock(stencilsDir, aheadSnapshots)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("loom: PlanTable: snapshot paragraph: %w", err)
	}
	forks := cfg.Plan.Lenses != ""
	leadValues := map[string]string{"self_check": selfCheck}
	if forks {
		lensDirective, err := planLensDirective(layout, dirs, stencilsDir, specsDir, cfg.Plan.Lenses, choice.Engine, fixerOn)
		if err != nil {
			return seatengine.Table{}, fmt.Errorf("loom: PlanTable: %w", err)
		}
		leadValues[twilldirective.MarkerName] = setOffParagraph(lensDirective)
	}

	lead := seatengine.Seat{
		Stencil:       planStencil,
		ModelChoice:   choice,
		ModelKey:      PlanModel,
		Outputs:       []string{planparser.PlanOverview(layout.AnchorPath())},
		ConfigRole:    agentconfig.RolePlan,
		Values:        leadValues,
		ForkSubagents: forks,
	}
	if forks {
		// The lens directive tells the lead to fork and to end its turn while forks are outstanding,
		// which a provider must wake it from.
		lead.Requires = []shuttleengine.Requirement{shuttleengine.RequirementBackgroundWake}
	}

	overviewPath := lead.Outputs[0]
	return seatengine.Table{
		RolePrefix: planRole,
		Segment:    segmentcolor.Plan,
		Timeout:    time.Duration(cfg.Plan.TimeoutMin) * time.Minute,
		Values: map[string]string{
			"decision_record_path": DiscussionDecisionRecord(layout),
			"relevant_path":        DiscussionRelevant(layout),
			"plan_dir":             planparser.PlanDir(layout.AnchorPath()),
			"overview_path":        overviewPath,
			"specs_dir":            specsDir,
			"gate_tiers":           gateTiers,
			subagentModelKey:       cfg.SubagentModel,
			"pattern_directive":    patternDirective,
			friction.MarkerName:    frictionDirective,
			"ahead_snapshots":      aheadBlock,
		},
		Optional: []string{"pattern_directive", friction.MarkerName, twilldirective.MarkerName, "ahead_snapshots"},
		Seats:    []seatengine.Seat{lead},
	}, nil
}

// aheadSnapshotsBlock renders the paragraph that names snapshotDirs as design context, set off on its own.
// No directory renders nothing.
func aheadSnapshotsBlock(stencilsDir string, snapshotDirs []string) (string, error) {
	if len(snapshotDirs) == 0 {
		return "", nil
	}
	content, err := stencilstore.Read(stencilsDir, planAheadStencil)
	if err != nil {
		return "", err
	}
	list := make([]string, len(snapshotDirs))
	for i, dir := range snapshotDirs {
		list[i] = "- `" + dir + "`"
	}
	rendered, err := stencil.Fill([]byte(stencil.StripLeadingComment(string(content))), map[string]string{"snapshot_dirs": strings.Join(list, "\n")})
	if err != nil {
		return "", err
	}
	return setOffParagraph(strings.TrimSpace(string(rendered))), nil
}
