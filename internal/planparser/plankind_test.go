// plankind_test.go checks that the plan kind registry covers every declared kind,
// and that every shipped glyph alphabet is one quarry's glyph parse implements.

package planparser

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/glyph"
)

func TestPlanKinds_CoverEveryDeclaredKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.PlanKinds() {
		if _, ok := planKinds[kind]; !ok {
			t.Errorf("planKinds has no entry for the plan kind %s; want one per declared kind", kind)
		}
	}
}

func TestShippedGlyphAlphabets_AreOnesQuarryParses(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, row := range langtable.Shipped().Rows() {
		if row.Plan.GlyphAlphabet == "" {
			continue
		}
		_, err := glyph.Parse(glyph.Language(row.Plan.GlyphAlphabet), "a#")
		var parseErr *glyph.ParseError
		if errors.As(err, &parseErr) && parseErr.Reason == glyph.ReasonUnsupportedLanguage {
			t.Errorf("row %q: glyph.Parse(%q, \"a#\") = %v; want an alphabet quarry implements", row.Name, row.Plan.GlyphAlphabet, err)
		}
	}
}
