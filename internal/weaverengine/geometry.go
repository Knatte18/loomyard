// `geometry.go` declares Weaver's run and scratch directories, and `Geometry`, the paths and Git it is told at construction.
// `Dir`, `ReportsDir`, `ScratchDir` and `PromptsDir` build Weaver's paths from the told anchor root.

package weaverengine

import (
	"path"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

const (
	// journalFileName is the run journal's fixed filename inside the run directory.
	journalFileName = "journal.md"
	// outcomeFileName is the run's outcome record's fixed filename inside the run directory.
	outcomeFileName = "outcome.yaml"
	// reportsDirName is the reports directory's name inside the run directory.
	reportsDirName = "reports"
	// promptsDirName is the prompts directory's name inside the scratch directory.
	promptsDirName = "prompts"
)

// Dir returns Weaver's durable run directory under the told `anchorRoot`.
// It lives under `_lym`, which is synced and tracked, unlike the never-tracked scratch directory.
func Dir(anchorRoot string) string {
	return filepath.Join(anchorRoot, lymdirs.LymDirName, lymdirs.WeaverDirName)
}

// DirRel returns `Dir`'s anchor-relative form, `_lym/weaver`, always with forward slashes.
func DirRel() string {
	return path.Join(lymdirs.LymDirName, lymdirs.WeaverDirName)
}

// ReportsDir returns the directory holding Weaver's per-attempt report files and verify fixer replies.
func ReportsDir(anchorRoot string) string {
	return filepath.Join(Dir(anchorRoot), reportsDirName)
}

// ScratchDir returns the base directory for Weaver's never-tracked artifacts: the rendered prompts and every lock.
func ScratchDir(anchorRoot string) string {
	return filepath.Join(anchorRoot, lymdirs.DotLymDirName, lymdirs.WeaverDirName)
}

// PromptsDir returns the directory holding Weaver's rendered batch and verify fixer prompts.
func PromptsDir(anchorRoot string) string {
	return filepath.Join(ScratchDir(anchorRoot), promptsDirName)
}

// JournalPath returns the run journal's path inside runDir.
func JournalPath(runDir string) string {
	return filepath.Join(runDir, journalFileName)
}

// OutcomePath returns the run's outcome record's path inside runDir.
func OutcomePath(runDir string) string {
	return filepath.Join(runDir, outcomeFileName)
}

// Geometry is the set of paths Weaver is told at construction and never derives, plus the Git it reads them through.
// No method validates or recomputes a field: the caller populates every path field with a usable absolute path.
type Geometry struct {
	// AnchorRoot is the base of the `_lym` and `.lym` directories.
	AnchorRoot string
	// WorktreeRoot is the root of the worktree the git calls read.
	WorktreeRoot string
	// PaneCwd is the directory every Weaver strand's pane runs in.
	PaneCwd    string
	RunDir     string
	ReportsDir string
	PromptsDir string
	ScratchDir string
	// StencilsDir is the told absolute directory the prompt stencils are read from at call time.
	StencilsDir string
	// SpecsDir is the told absolute directory the deployed normative specs are read from.
	SpecsDir string
	PlanDir  string
	// PlanDefault says which language a plan that names none is of.
	PlanDefault langtable.PlanDefault
	// VerifyDir is the told directory of the worktree's verified-tree record, running marker and verify log.
	VerifyDir string
	// GateSlots is the told pool every gate run acquires a gate slot from.
	GateSlots *gateslot.Pool
	// GateWaitDir is the told per-worktree directory a slotted gate run writes its wait record into.
	GateWaitDir string
	GateConfig  func() (gateslot.Config, error)
	// ParentName is the told parent agent name.
	// Empty means no parent.
	ParentName string
	// DecisionRecordPath is the told path of the decision record that declares the task's PATTERN changes.
	DecisionRecordPath string
	// Git is the git surface worktree reads go through.
	// Nil means the real repository on disk.
	Git   Git
	Index planindex.Index
	// VerifyHold is the told pause hold for verify runs.
	// Nil holds nothing.
	VerifyHold *verifytree.PauseHold
}

// runPlan returns the shared machinery's view of g.
func (g Geometry) runPlan() runplan.Geometry {
	return runplan.Geometry{
		WorktreeRoot: g.WorktreeRoot,
		PlanDir:      g.PlanDir,
		RunDir:       g.RunDir,
		Git:          g.git(),
		Index:        g.Index,
	}
}

// git returns the Git the geometry carries, or the real Git when it carries none.
func (g Geometry) git() Git {
	if g.Git != nil {
		return g.Git
	}
	return NewGit()
}
