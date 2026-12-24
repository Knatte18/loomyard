// engine.go defines Engine, the package's entry object, and the Half identity both halves of a round report.
// Engine.Review (review.go) and Engine.Fix (fix.go) are its two entry points.

package burlerengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Engine drives the review and fix halves of burler rounds.
// It resolves Profile paths against the worktree root,
// and Profile.ClusterFan against the lens and fan library it was built with.
type Engine struct {
	seats       *seatengine.Engine
	geom        Geometry
	cfg         lenses.Config
	stencilsDir string
	frictionDir string
	// languageSkills are the hub's language skills a code round's seats load after the burler role's skills; empty for none.
	languageSkills []string
}

// seatSkills returns the skills every seat of p's half loads:
// the engine's language skills when p marks a code round, and nil otherwise.
// The role's own skills, which agents.yaml sets for role `burler`, are not among them.
func (e *Engine) seatSkills(p *Profile) []string {
	if !p.LanguageSkills {
		return nil
	}
	return e.languageSkills
}

// New returns an Engine ready to run halves.
// It resolves relative Profile paths against geom.WorktreeRoot, and any Profile.ClusterFan against cfg.
// cfg is the lens and fan library in lenses.yaml, loaded by lenses.Load.
// The halves run over shuttle.
// geom is the told geometry, built by hubgeom.BurlerGeometry in hub mode.
// stencilsDir is the absolute stencils directory.
// The halves read their seat and instruction stencils from it at call time.
// frictionDir is told rather than derived, under the Told-Geometry Invariant: burlerengine must not import loomengine.
// An empty frictionDir means Tier 2 is off for this engine.
// languageSkills are the hub's language skills a code round's seats load after the burler role's skills, empty for none.
func New(shuttle seatengine.Shuttle, geom Geometry, cfg lenses.Config, stencilsDir, frictionDir string, languageSkills []string) *Engine {
	seats := seatengine.New(shuttle, seatengine.Geometry{
		WorktreeRoot:  geom.WorktreeRoot,
		AnchorPath:    geom.AnchorPath,
		StencilsDir:   stencilsDir,
		DefaultEngine: geom.DefaultEngine,
		ParentName:    geom.ParentName,
		Shortname:     geom.Shortname,
		Slug:          geom.Slug,
	})
	return &Engine{seats: seats, geom: geom, cfg: cfg, stencilsDir: stencilsDir, frictionDir: frictionDir, languageSkills: languageSkills}
}

// withForkTarget returns table with each seat that may fork told the repository its forks must leave unchanged.
func (e *Engine) withForkTarget(table seatengine.Table) seatengine.Table {
	for i := range table.Seats {
		if table.Seats[i].ForkSubagents {
			table.Seats[i].ForkTargetDir = e.geom.RepoRoot
		}
	}
	return table
}

// seatEngine returns the engine a half runs on, and that its instruction files are rendered for.
// It is the engine choice names, else the geometry's DefaultEngine.
func (e *Engine) seatEngine(choice shuttleengine.ModelChoice) string {
	if choice.Engine != "" {
		return choice.Engine
	}
	return e.geom.DefaultEngine
}

// Half is one half of a round.
// It carries the identities, last message and kept run directory a caller needs when the outcome is not done.
type Half struct {
	SessionID            string
	StrandGUID           string
	LastAssistantMessage string
	// APIError is the provider's error text when the half ended or died stalled on an API error.
	// DeathCause is shuttleengine.SessionCauseAPIError when it did so with a stall a re-run may clear.
	APIError   string
	DeathCause string
	// RunDir is the kept shuttle run directory.
	// It lets an operator inspect the run's artifacts when the half dies or times out.
	RunDir string
	// StartError is the start error of a half that never started, empty for a half that started.
	// It names the run dir, the strand, and whether the strand was removed.
	StartError string
	// StartedAt and EndedAt are the half's shuttle run times, zero for a half that produced no terminal result.
	StartedAt time.Time
	EndedAt   time.Time
	// Usage is the half's session token reading, forks included; unknown unless the run's engine reads usage.
	Usage shuttleengine.SessionUsage
	// Engine is the name of the engine the half's run used, empty for a half that never started.
	Engine string
}

// repairReportBeforeGate returns a gate that gives the result of told, a fix half's own gate,
// and on a failure that is not terminal also instructs the fixer to rewrite fixerReportPath.
// The fixer writes that report before its gate runs,
// so without a rewrite the judge would consume a report on a state the repair has since changed.
//
// Each call of the returned gate calls told exactly once.
// A non-nil error, a passing result or a terminal one comes back verbatim:
// a terminal failure, such as a budget-only stop, ends the session with no re-prompt, so no repair follows it.
// On any other failing result, GateResult.Findings gains a blank line and an instruction naming fixerReportPath,
// to rewrite the report to reflect the repair the agent is about to make.
// The instruction must never go on the Send line, which must stay a single line.
func repairReportBeforeGate(told shuttleengine.Gate, fixerReportPath string) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		result, err := told()
		if err != nil || result.Passed || result.Terminal {
			return result, err
		}
		result.Findings += fmt.Sprintf(
			"\n\nThis round's own fixer report (%s) was written before this gate ran. Rewrite it to reflect the repair you are about to make.",
			fixerReportPath,
		)
		return result, nil
	}
}
