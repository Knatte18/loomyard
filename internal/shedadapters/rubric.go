// rubric.go holds ReadRubric, which reads a stencil-sourced rubric, strips its banner and fills its markers,
// and the notes a Bouncer fills them from.

package shedadapters

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// noNote is what each optional rubric marker renders when its note is blank.
const noNote = "none"

// RubricNotes are the optional notes a rubric's markers are filled from.
// A blank note fills its marker as `none`, and a rubric with no such marker ignores it.
type RubricNotes struct {
	// RunRecord fills run_record with the rendered run record of the plan's batches; only the Plan-Review rubric carries it.
	RunRecord string
	// GateTiers fills gate_tiers with the rendered tier and gate-list lines; only the Plan-Review rubric carries it.
	GateTiers string
	// Amendment fills amendment with the note scoping an amendment generation's review to changes since its base.
	Amendment string
	// ReviewBase fills review_base with the commit the Code-Review rubric's review range starts from.
	ReviewBase string
	// WithPlan says the answer key holds a plan, which renders a rubric's with_plan branches.
	WithPlan bool
}

// ReadRubric reads the rubric stencil name from stencilsDir and strips its stamp banner.
// Its fragments and engine blocks are written in place for engine, the engine of the seat the rubric is rendered for.
// It fills the markers with specsDir, stencilsDir and notes, and returns the filled text.
//
// specs_dir and stencils_dir are required by a rubric carrying their marker.
// A rubric with no marker renders unchanged.
//
// Only stencil-sourced rubrics go through here.
// A literal rubric string, author prose set through a config key, must not:
// a bare {{ in it fails to parse, and its text would take on specs_dir semantics it never had.
func ReadRubric(stencilsDir, engine, name, specsDir string, notes RubricNotes) (string, error) {
	raw, err := stencilstore.ReadForEngine(stencilsDir, engine, name)
	if err != nil {
		return "", fmt.Errorf("shedadapters: read rubric %q: %w", name, err)
	}
	stripped := stencil.StripLeadingComment(string(raw))
	withPlan := ""
	if notes.WithPlan {
		withPlan = "yes"
	}
	filled, err := stencil.Fill([]byte(stripped), map[string]string{
		"specs_dir":    specsDir,
		"stencils_dir": stencilsDir,
		"run_record":   noteOrNone(notes.RunRecord),
		"gate_tiers":   noteOrNone(notes.GateTiers),
		"amendment":    noteOrNone(notes.Amendment),
		"review_base":  noteOrNone(notes.ReviewBase),
		"with_plan":    withPlan,
	})
	if err != nil {
		return "", fmt.Errorf("shedadapters: read rubric %q: %w", name, err)
	}
	return string(filled), nil
}

// noteOrNone returns note, or `none` when it is blank.
func noteOrNone(note string) string {
	if strings.TrimSpace(note) == "" {
		return noNote
	}
	return note
}

// rubricNotes gathers the notes that fill the rubric's markers.
// Each note is blank when no function is configured for it.
func (b *Bouncer) rubricNotes() RubricNotes {
	notes := RubricNotes{GateTiers: b.cfg.GateTiers, Amendment: AmendmentNote(b.cfg.RunDir), WithPlan: b.cfg.WithPlan}
	if b.cfg.RunRecord != nil {
		notes.RunRecord = b.cfg.RunRecord()
	}
	if b.cfg.ReviewBase != nil {
		base, err := b.cfg.ReviewBase()
		if err != nil {
			logger.Warn("shedadapters: Bouncer: read the review base", "bouncer", b.cfg.Name, "error", err)
		}
		notes.ReviewBase = base
	}
	return notes
}
