// alphabet_test.go checks that every glyph alphabet the shipped language table names has complete code in alphabetCodes,
// so a row that adds an alphabet fails here rather than panicking in a plan's validation.

package planglyph

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/glyph"
)

func TestAlphabetCodes_CoverEveryTableAlphabet(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, row := range langtable.Shipped().Rows() {
		alphabet := row.Plan.GlyphAlphabet
		if alphabet == "" {
			continue
		}
		code, ok := alphabetCodes[glyph.Language(alphabet)]
		if !ok {
			t.Errorf("language row %q names the glyph alphabet %q, which has no entry in alphabetCodes", row.Name, alphabet)
			continue
		}
		missing := map[string]bool{
			"displayName":        code.displayName == "",
			"declarationOwner":   code.declarationOwner == nil,
			"renameDeclaration":  code.renameDeclaration == nil,
			"interfaceMethod":    code.interfaceMethod == nil,
			"resignAccepted":     code.resignAccepted == nil,
			"resignWay":          code.resignWay == nil,
			"nameFailureWay":     code.nameFailureWay == nil,
			"rejectedBodyWay":    !code.namesRejectedBodies && code.rejectedBodyWay == "",
			"selfGlyphHolds":     code.selfGlyphHolds == nil,
			"mayDeclareUnread":   code.mayDeclareUnread == nil,
			"sameOwner":          code.sameOwner == nil,
			"classifyCandidates": code.classifyCandidates == nil,
			"checkMove":          code.checkMove == nil,
			"skipComments":       code.skipComments == nil,
		}
		for field, isMissing := range missing {
			if isMissing {
				t.Errorf("language row %q names the glyph alphabet %q, whose alphabetCodes entry leaves %s unset", row.Name, alphabet, field)
			}
		}
	}
}
