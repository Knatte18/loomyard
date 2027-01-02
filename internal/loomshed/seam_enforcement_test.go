// seam_enforcement_test.go enforces the Told-Geometry Invariant: production code here is told its absolute paths
// and has no direct import of internal/lymcwd; a transitive one, as through internal/loomengine, is allowed.
// Never rename it to leaf_enforcement_test.go: that name is for leaf packages, and this package is a seam.

package loomshed

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// loomshedAllowedImports are the only non-stdlib import paths production code in this package may use.
var loomshedAllowedImports = []string{
	// internal/agentdirs moves a stop marker from the place an earlier build told its writer; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/agentdirs",
	"github.com/Knatte18/loomyard/internal/shedengine",
	"github.com/Knatte18/loomyard/internal/gateslot",
	"github.com/Knatte18/loomyard/internal/shedadapters",
	// internal/weaverengine reads the run state and holds Weaver's run deps.
	// It is told the anchor and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/weaverengine",
	"github.com/Knatte18/loomyard/internal/loomengine",
	// internal/runplan is the shared run state the done-card readers read;
	// it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/runplan",
	"github.com/Knatte18/loomyard/internal/planparser",
	// internal/planindex is the cgo-free seam the plan gates resolve through.
	// The resolve-backed implementation, internal/planglyph, links tree-sitter and stays out of this package for good.
	"github.com/Knatte18/loomyard/internal/planindex",
	"github.com/Knatte18/loomyard/internal/discussionparser",
	// internal/partsparser reads the parts file for the parts gate, the part check and the join check.
	// It is told the worktree's anchor path and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/partsparser",
	// internal/impactset parses the `//lym:seam` markers of the package directories it is told and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/impactset",
	"github.com/Knatte18/loomyard/internal/batcher",
	// internal/configengine carries the told Dirs the batcher-backed rows load through.
	// It resolves no geometry.
	"github.com/Knatte18/loomyard/internal/configengine",
	"github.com/Knatte18/loomyard/internal/state",
	// internal/logger lets the gate producers here surface their determined findings.
	// It resolves no geometry, so it cannot drag cwd resolution in.
	"github.com/Knatte18/loomyard/internal/logger",
	// internal/shuttleengine is imported for the type names Gate and GateResult and no behaviour,
	// so it does not widen the package's own geometry footprint.
	"github.com/Knatte18/loomyard/internal/shuttleengine",
	// internal/verifytree is the shared plan-verify function.
	// It is told its worktree and verify directory and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/verifytree",
	// internal/commentlint is the round gate's comment lint.
	// It is told the worktree and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/commentlint",
	// internal/patternlint and internal/pattern are the round gate's headroom lint and the finding type it returns.
	// Both are told the worktree and resolve no geometry.
	"github.com/Knatte18/loomyard/internal/patternlint",
	"github.com/Knatte18/loomyard/internal/pattern",
	// internal/gitrepo is the go-git read that checks a Publish failure record's merge commit and a recorded pass's commit.
	// It is told the worktree and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/gitrepo",
	// internal/shedverbs is imported for the two interrupt-policy words and no behaviour.
	// It imports no lymcwd, so the told-geometry membership holds.
	"github.com/Knatte18/loomyard/internal/shedverbs",
	// github.com/Knatte18/quarry/glyph is the cgo-free glyph grammar.
	"github.com/Knatte18/quarry/glyph",
	// internal/lymdirs names the two root directory names and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/lymdirs",
	// internal/fsx writes the Record-Write row's files atomically.
	// It is told absolute paths and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/fsx",
	// internal/samplerengine holds the Sampler-Session row's record and reads and writes it at the paths it is told.
	// It resolves no geometry.
	"github.com/Knatte18/loomyard/internal/samplerengine",
	// internal/pawlengine supplies the Beam-Await row-name constant for the operator-wait list.
	// It resolves no geometry here.
	"github.com/Knatte18/loomyard/internal/pawlengine",
	// internal/shedtransient classifies a session start failure as transient or not.
	// It resolves no geometry.
	"github.com/Knatte18/loomyard/internal/shedtransient",
	// gopkg.in/yaml.v3 decodes and encodes the amendment record, which is YAML.
	// The package still resolves no geometry: the record's path is told.
	"gopkg.in/yaml.v3",
	// internal/raddleparser is the proposal parser and its finding type.
	// It is handed bytes and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/raddleparser",
	// internal/boardengine is the filing type and the re-check error Raddle-File's seams carry.
	// No geometry is resolved through it.
	"github.com/Knatte18/loomyard/internal/boardengine",
	// internal/output recognises a CLI error envelope line in an entry body.
	// It imports only the standard library and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/output",
	// internal/notebooklint finds the changed notebooks that hold outputs, for the round gate's notebook lint.
	// It is told the worktree and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/notebooklint",
	// internal/langtable holds the language rows the citation and Go-doc checks read.
	// It is a leaf that resolves no geometry.
	"github.com/Knatte18/loomyard/internal/langtable",
	// internal/parentlock supplies the error of a paused lock wait, which the DependencyAwait row halts on.
	// It is told its directory and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/parentlock",
	// internal/pacedwait paces the Sampler-Session row's wait.
	// It imports only the standard library and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/pacedwait",
	// internal/rowsession keeps the Sampler-Session row's agent session through the seams it is told.
	// It resolves no geometry.
	"github.com/Knatte18/loomyard/internal/rowsession",
	// internal/markdownquote fences the entry body the decision record quotes.
	// It imports only the standard library and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/markdownquote",
	// internal/lostchecks is the report the Lost-Checks row halts on.
	// It is pure and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/lostchecks",
}

func TestToldGeometryInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/loomshed", loomshedAllowedImports...)
}
