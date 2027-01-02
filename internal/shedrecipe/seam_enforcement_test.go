// seam_enforcement_test.go enforces the told-geometry rule on this package:
// production code takes every absolute path it operates on from its caller and never imports internal/lymcwd directly.
// It checks an allowlist, not a bare lymcwd denylist, so that anything else that drags geometry resolution in fails too;
// the list is long because this package is the wiring layer, and a transitive import of internal/lymcwd is legal.

package shedrecipe

import (
	"go/parser"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// shedrecipeAllowedImports are the only non-stdlib import paths production code in this package may
// use.
var shedrecipeAllowedImports = []string{
	"github.com/Knatte18/loomyard/internal/shedengine",
	"github.com/Knatte18/loomyard/internal/discussionparser",
	"github.com/Knatte18/loomyard/internal/shedadapters",
	"github.com/Knatte18/loomyard/internal/loomshed",
	// internal/lymdirs is imported for the directory names of the review snapshot cache;
	// it is a stdlib-free leaf and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/lymdirs",
	// internal/loomengine is imported for the RaddleMode type of RaddleWriteEnv.Table; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/loomengine",
	"github.com/Knatte18/loomyard/internal/modelspec",
	"github.com/Knatte18/loomyard/internal/seatengine",
	"github.com/Knatte18/loomyard/internal/segmentcolor",
	"github.com/Knatte18/loomyard/internal/landingshed",
	"github.com/Knatte18/loomyard/internal/planindex",
	"github.com/Knatte18/loomyard/internal/battenshed",
	"github.com/Knatte18/loomyard/internal/preflightshed",
	// internal/weaverengine is imported for the told StateDeps type of Env.RunState; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/weaverengine",
	"github.com/Knatte18/loomyard/internal/burlerengine",
	// internal/configengine is imported for the told Dirs type the batcher-backed rows load through; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/configengine",
	"github.com/Knatte18/loomyard/internal/shuttleengine",
	// internal/agentname is imported to validate a row's role_prefix; it forms no name here.
	"github.com/Knatte18/loomyard/internal/agentname",
	// internal/verifytree is imported for the told PauseHold type of Env.VerifyHold and for the ParentMerge the entries bind.
	// It resolves no geometry.
	"github.com/Knatte18/loomyard/internal/verifytree",
	// internal/gateslot is imported for the Config type that Env.GateConfig reads; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/gateslot",
	// internal/darnengine is imported for the setting naming the darn writer's model; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/darnengine",
	// internal/driftengine is imported for the Drift producers and the told Deps type of Env.Drift; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/driftengine",
	// internal/pawlengine is imported for the pawl producers and the told Deps type of Env.Pawl; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/pawlengine",
	// internal/hardenshed is imported for the told Campaign type of Env.Harden and the HardenFix row.
	// It takes absolute paths and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/hardenshed",
	// internal/agentconfig is imported for the Role a seat table names; it is a leaf and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/agentconfig",
	// internal/logger is imported to warn that a row runs no guard pass; it resolves no geometry.
	"github.com/Knatte18/loomyard/internal/logger",
	// internal/langtable is imported for the PlanDefault type of Env.PlanDefault; it is a leaf and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/langtable",
	// internal/lostchecks is imported for the Report type of Env.LostChecks; it is pure and resolves no geometry.
	"github.com/Knatte18/loomyard/internal/lostchecks",
	// internal/planparser is imported for the relative plan directory an answer key names; only that name is read here.
	"github.com/Knatte18/loomyard/internal/planparser",
}

// shedrecipeDeniedLymcwdImport is the exact import path the told-geometry rule excludes
// from this package's production files, named here so a violation of that specific rule is reported by name.
const shedrecipeDeniedLymcwdImport = "github.com/Knatte18/loomyard/internal/lymcwd"

func TestToldGeometryInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlistNoStale(t, "internal/shedrecipe", shedrecipeAllowedImports...)

	var deniedFound []string
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal/shedrecipe"}, Shallow: true}, func(f *scankit.File) {
		for _, imp := range f.AST(t, parser.ImportsOnly).Imports {
			if strings.Trim(imp.Path.Value, `"`) == shedrecipeDeniedLymcwdImport {
				deniedFound = append(deniedFound, f.Rel)
			}
		}
	})
	scankit.RequireFloor(t, scanned, 1, "shedrecipe denied-import scan")
	if len(deniedFound) > 0 {
		t.Errorf("Told-Geometry Invariant violated; %s imported directly in: %v", shedrecipeDeniedLymcwdImport, deniedFound)
	}
}
