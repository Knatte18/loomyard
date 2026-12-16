// merriambase.go computes the start base the batchifier prices Merriam's session from:
// the line count of the texts Merriam loads at start, plus a fixed figure for the system prompt and tools.
// The base enters only where a partition is formed; a recorded partition keeps the estimates it was formed with.

package websterengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// merriamFixedContext is the context, in tokens, of Merriam's system prompt, tools and the skills loaded at launch.
// tools/tokencount's Merriam fixed-context section re-measures it from real runs;
// the value changes only when the operator updates it from that report.
// It is the measured Merriam session start, 20600, minus the computed size of the texts the base covers.
// Those texts are 392 lines over the tree it was measured on:
// a 59-line instruction file, the Master stencil at 229 and its inlined PATTERN overview at 104.
// Each line weighs the template's context_per_line of 12,
// so the computed base reproduces the measured start over that tree.
// The fixed figure excludes every text the base counts,
// so it holds as well for a tree without that instruction file, whose base is smaller by its lines.
const merriamFixedContext = 20600 - 392*12

// MerriamBaseOf returns the start base for the given texts:
// their summed line count plus the fixed system-prompt-and-tools context.
// A text whose last line has no trailing newline counts that line too.
func MerriamBaseOf(texts ...string) batcher.StartBase {
	lines := 0
	for _, text := range texts {
		lines += strings.Count(text, "\n")
		if text != "" && !strings.HasSuffix(text, "\n") {
			lines++
		}
	}
	return batcher.StartBase{Lines: lines, Fixed: merriamFixedContext}
}

// MerriamBase returns the start base of the Merriam session described by geom.
// It prices the named instruction files that exist in the pane's working directory and the Master stencil.
// It prices the orchestrator PATTERN directive, with the changes the decision record declares.
// It also prices the plan's 00-overview.md.
// An absent instruction file adds nothing;
// any other failure is refused, naming the file and the cause, with no way forward.
func MerriamBase(geom Geometry, instructionFiles []string) (batcher.StartBase, error) {
	var texts []string
	for _, name := range instructionFiles {
		data, err := os.ReadFile(filepath.Join(geom.PaneCwd, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return batcher.StartBase{}, merriamBaseError(name, err)
		}
		texts = append(texts, string(data))
	}

	// Read raw, with the engine blocks unresolved: the count needs no engine, and each include line counts as one line.
	template, err := stencilstore.Read(geom.StencilsDir, "webster-template-master")
	if err != nil {
		return batcher.StartBase{}, merriamBaseError("webster-template-master", err)
	}
	// A record that fails to parse leaves its changes out: the master prompt render refuses on it, with the way forward that fits.
	patternChanges, err := discussionparser.DeclaredPatternChanges(geom.DecisionRecordPath)
	if err != nil {
		patternChanges = nil
	}
	directive, err := pattern.Directive(geom.PaneCwd, geom.WorktreeRoot, geom.StencilsDir, pattern.RoleOrchestrator, patternChanges)
	if err != nil {
		return batcher.StartBase{}, merriamBaseError("PATTERN.md", err)
	}
	overview, err := os.ReadFile(filepath.Join(geom.PlanDir, runplan.PlanOverviewFile))
	if err != nil {
		return batcher.StartBase{}, merriamBaseError(runplan.PlanOverviewFile, err)
	}
	texts = append(texts, string(template), directive, string(overview))

	return MerriamBaseOf(texts...), nil
}

// merriamBaseError names file and cause of a failed read for Merriam's start base; each caller adds its own way forward.
func merriamBaseError(file string, cause error) error {
	return fmt.Errorf("webster: compute Merriam's start base, reading %s: %w", file, cause)
}
