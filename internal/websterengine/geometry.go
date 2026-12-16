// geometry.go declares Geometry, the set of paths and the Git surface webster is told at construction.
// It declares the type only: no constructor, no validator and no default.
// The caller populates every path field with a usable absolute path.
// Hub mode builds one in hubgeom.WebsterGeometry, and standalone mode in standalonegeom.WebsterGeometry.
// The dependency direction is one-way: those packages import websterengine, never the reverse.

package websterengine

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// errNoIndex is returned by a call that needs the code index when Geometry.Index was never wired.
var errNoIndex = errors.New("webster: the geometry carries no code index; the CLI layer must set Geometry.Index")

// Geometry is the set of paths webster is told at construction and never derives, plus the Git it reads them through.
// No method validates or recomputes a field: the caller populates every path field with a usable absolute path.
type Geometry struct {
	// AnchorRoot is the base every _lym/.lym join and every module config read hangs off.
	AnchorRoot string
	// WorktreeRoot is the git worktree's root, the directory holding `.git` and go.mod.
	// PATTERN.md is read there when PaneCwd holds none.
	// Every git call opens the repository here, and the plan's card paths resolve against it.
	// In a hub whose anchor sits in a subdirectory it is above PaneCwd and AnchorRoot, never equal to them.
	// An empty WorktreeRoot yields no PATTERN directive.
	WorktreeRoot string
	// PaneCwd is the directory every webster session's pane runs in.
	// Transcript-relative write paths resolve against it, so it is the fork-audit workdir.
	// The gate runs use it as their working directory.
	// The prompts render {{.worktree_root}} and the plan directory's spelling from it.
	// The session's instruction files and its `_lym` and `.lym` are read under it.
	PaneCwd string
	// WebsterDir is the told path to webster's durable run state directory (state.json,
	// outcome.yaml).
	WebsterDir string
	// ReportsDir is the told path to the directory holding webster's per-batch report files.
	ReportsDir string
	// PromptsDir is the told path to the directory holding webster's rendered fork prompts.
	PromptsDir string
	// ScratchDir is the told path to the base directory for webster's never-tracked artifacts.
	// It holds the rendered fork prompts and every *.lock.
	ScratchDir string
	// StencilsDir is the told absolute directory the prompt stencils are read from at call time.
	StencilsDir string
	// SpecsDir is the told absolute directory the deployed normative specs are read from.
	// The agent the prompt is handed to reads them, never Go.
	// Like every field, it must be populated with a usable absolute path by the caller.
	SpecsDir string
	// PlanDir is the told directory planparser parses.
	PlanDir string
	// VerifyDir is the told directory of the worktree's verified-tree record, running marker and verify log.
	// The webster verify gate reads it.
	VerifyDir string
	// FrictionDir is the told absolute directory the run's sessions write their friction notes in.
	// An audit's way forward keeps a changed note that exists there, since restoring it could delete a new note.
	// Empty means no friction directory, as in standalone mode.
	FrictionDir string
	// GateSlots is the told pool every webster gate run acquires a gate slot from.
	// Nil in standalone mode, where there is no hub, and runs unslotted.
	GateSlots *gateslot.Pool
	// GateWaitDir is the told per-worktree directory a slotted card-verify rerun writes its wait record into.
	// Empty in standalone mode, where no pool means no wait.
	GateWaitDir string
	// GateConfig is the told reader of the gate config the verify gate renders its `webster` gate call from.
	// It is read at each call, so an edit between two arrivals takes effect.
	// A refusal it returns names `lym config gate`.
	GateConfig func() (gateslot.Config, error)
	// CodeRunConfinement is the told reader of the tenter a card's raw Verify line runs inside at a record-batch re-run.
	// It is read once per such line, and its error fails the line before it runs.
	// Nil runs every line outside tenter, as standalone mode does.
	CodeRunConfinement func() (tenting.Confinement, error)
	// ParentName is the told parent agent name the master and recovery prompts render their parent directive from.
	// Empty means no parent, which renders the no-parent variant.
	ParentName string
	// DecisionRecordPath is the told decision record that the master and recovery prompts read from.
	// They take the task's declared PATTERN changes from it, and the master prompt takes the parent's added decisions.
	// Empty means none, which renders no declared changes and no parent decision; standalone mode leaves it empty.
	DecisionRecordPath string
	// Git is the git surface every worktree read goes through, such as the head-SHA capture and the dirty check.
	// Nil means the real repository on disk, which is what every constructor leaves.
	// It derives no path.
	// It is a field here because every function that reads git already receives the Geometry.
	Git Git
	// NoFollow is set when another process writes the worktree and must not steer the caller through a link.
	// A reset then opens its run lock, batch report and state lease without following one.
	// Every constructor leaves it false.
	NoFollow bool
	// Index is the code index the plan gates and the batch delta checks call.
	// The CLI layer sets it.
	// hubgeom and standalonegeom leave it empty, because they sit below cliwire and must not link the index.
	// A call that reaches a nil Index returns an error naming the missing wiring.
	Index planindex.Index
	// VerifyHold is the told pause hold the verify gate passes to every Verify.
	// A pause covering the run holds the verify until the resume.
	// Nil holds nothing.
	// The CLI layer sets it; hubgeom and standalonegeom leave it nil.
	VerifyHold *verifytree.PauseHold
}

// ConflictDir returns the implementer-neutral directory holding the plan-conflict record and the last-routed conflict.
func (g Geometry) ConflictDir() string {
	return runplan.ConflictDir(g.AnchorRoot)
}

// index returns the geometry's code index, or errNoIndex when none was wired.
func (g Geometry) index() (planindex.Index, error) {
	if g.Index == nil {
		return nil, errNoIndex
	}
	return g.Index, nil
}
