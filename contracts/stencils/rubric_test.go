// rubric_test.go pins which top-level markers a Bouncer or Burler rubric may carry.
// It also pins that every rubric renders through the production render helper.
// It also pins that both review rubrics name their writer's deployed stencil path.
// It also pins that a planless code review's rubric and the texts codeReviewerTexts lists name no plan, card or batch.

package stencils

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// rubricMarkerAllowlist is the complete set of top-level stencil markers a rubric may carry.
// These markers are filled at read time, with the rubric as its own template.
// A marker outside this set would sit inside the value the Bouncer and Burler prompts interpolate the rubric as.
// The fill's required-marker check cannot see such a marker, so this test must fail on it.
var rubricMarkerAllowlist = map[string]bool{"specs_dir": true, "stencils_dir": true, "run_record": true, "gate_tiers": true, "amendment": true, "review_base": true}

// planWordPattern matches a word that names a plan or a part of one.
var planWordPattern = regexp.MustCompile(`(?i)\b(?:plans?|cards?|batch(?:es)?)\b`)

// codeReviewerTexts are the instruction files and rule fragments scanned beside the rubric.
// Each is read whether or not the run has a plan.
var codeReviewerTexts = []string{
	"burler-step-1-explore", "burler-step-review", "burler-review-format",
	"loom-fragment-test-economy", "loom-fragment-tests-not-run", "loom-fragment-tooling-names",
	"pattern-fragment-changes", "pattern-fragment-entry-bar",
}

func TestLoomRubrics(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		def  []byte
		// writer is the stencil the rendered rubric must name; empty for a rubric that names none.
		writer string
		// namesSpecs is whether the rubric carries the specs_dir marker, so its rendered text holds the specs directory.
		namesSpecs bool
	}{
		{"loom-rubric-discussion-review", LoomRubricDiscussionReview, "loom-template-discussion", true},
		{"loom-rubric-plan-review", LoomRubricPlanReview, "loom-template-plan", true},
		{"loom-rubric-code-review", LoomRubricCodeReview, "", true},
		{"loom-rubric-code-review-brief", LoomRubricCodeReviewBrief, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			markers, err := stencil.TopLevelMarkers(tt.def)
			if err != nil {
				t.Fatalf("stencil.TopLevelMarkers(%s) = _, %v; want nil error", tt.name, err)
			}
			// Every rubric gets the same allowed set: an asymmetric rule across them is how the next author loses the invariant.
			for _, marker := range markers {
				if !rubricMarkerAllowlist[marker] {
					t.Errorf("%s carries the top-level marker %q, which is outside the marker allowlist %v", tt.name, marker, rubricMarkerAllowlist)
				}
			}

			dir := t.TempDir()
			// Every registered stencil is written so the fragments a rubric includes resolve.
			for _, name := range Registry().Names() {
				def, _ := Registry().Default(name)
				path := stencilstore.Path(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("os.MkdirAll(%q) = %v; want nil error", filepath.Dir(path), err)
				}
				if err := os.WriteFile(path, def, 0o644); err != nil {
					t.Fatalf("os.WriteFile(%q) = %v; want nil error", path, err)
				}
			}

			const record = "Weaver has begun these batches: batch 1 (done)."
			const tier = "- tier1: the hub's first tier"
			const amendment = "Review only the change since commit abc123."
			const reviewBase = "0123abcd4567ef"
			// The rubric is also rendered because the marker-set check cannot see a bare "{{" an author writes in prose:
			// it has no marker name to inspect,
			// so it becomes a runtime parse-template error only once the rubric is filled.
			got, err := shedadapters.ReadRubric(dir, "", tt.name, "/abs/specs/dir", shedadapters.RubricNotes{
				RunRecord: record, GateTiers: tier, Amendment: amendment, ReviewBase: reviewBase, WithPlan: true,
			})
			if err != nil {
				t.Fatalf("shedadapters.ReadRubric(%q, %q) = _, %v; want nil error", dir, tt.name, err)
			}
			if carriesRecord := strings.Contains(got, record); carriesRecord != (tt.name == "loom-rubric-plan-review") {
				t.Errorf("rendered %s carries the run record = %v; only the Plan-Review rubric carries the marker", tt.name, carriesRecord)
			}
			if carriesTier := strings.Contains(got, tier); carriesTier != (tt.name == "loom-rubric-plan-review") {
				t.Errorf("rendered %s carries the gate tier line = %v; only the Plan-Review rubric carries the marker", tt.name, carriesTier)
			}
			if !strings.Contains(got, amendment) {
				t.Errorf("rendered %s does not carry the amendment note; every rubric carries the marker", tt.name)
			}
			if carriesBase := strings.Contains(got, "git diff "+reviewBase+"..HEAD"); carriesBase != (tt.name == "loom-rubric-code-review" || tt.name == "loom-rubric-code-review-brief") {
				t.Errorf("rendered %s carries the review range over the review base = %v; only the Code-Review rubrics carry the marker", tt.name, carriesBase)
			}
			if carriesSpecs := strings.Contains(got, "/abs/specs/dir"); carriesSpecs != tt.namesSpecs {
				t.Errorf("rendered %s carries the specs directory = %v; want %v", tt.name, carriesSpecs, tt.namesSpecs)
			}
			if strings.HasPrefix(tt.name, "loom-rubric-code-review") {
				if !planWordPattern.MatchString(got) {
					t.Errorf("rendered %s with a plan names no plan; want its plan checks", tt.name)
				}
				planless, err := shedadapters.ReadRubric(dir, "", tt.name, "/abs/specs/dir", shedadapters.RubricNotes{ReviewBase: reviewBase})
				if err != nil {
					t.Fatalf("shedadapters.ReadRubric(%q, %q) without a plan = _, %v; want nil error", dir, tt.name, err)
				}
				texts := map[string]string{tt.name: planless}
				for _, name := range codeReviewerTexts {
					text, err := stencilstore.ReadForEngine(dir, "", name)
					if err != nil {
						t.Fatalf("stencilstore.ReadForEngine(%q) = _, %v; want nil error", name, err)
					}
					texts[name] = stencil.StripLeadingComment(string(text))
				}
				for name, text := range texts {
					for _, line := range strings.Split(text, "\n") {
						if planWordPattern.MatchString(line) {
							t.Errorf("%s, read by a code review without a plan, names one: %q", name, line)
						}
					}
				}
			}
			if tt.writer == "" {
				return
			}
			// The comparison is slash-normalised: the rubric text joins with "/", but the rendered prefix uses the OS separator.
			want := filepath.ToSlash(stencilstore.Path(dir, tt.writer))
			if !strings.Contains(filepath.ToSlash(got), want) {
				t.Errorf("rendered %s does not contain the writer stencil path %q", tt.name, want)
			}
		})
	}
}
