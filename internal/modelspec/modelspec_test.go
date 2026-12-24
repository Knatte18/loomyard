// modelspec_test.go pins that every accepted bracket key spelling normalizes to a known parameter key.

package modelspec

import "testing"

import "github.com/Knatte18/loomyard/internal/testkit/tiergate"

//testtiming:keep pins that every bracketKeys spelling normalizes to a knownParams key, which the template load never reaches
func TestBracketKeys_ContainedInKnownParams(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for bracketSpelling, canonicalKey := range bracketKeys {
		if !knownParams[canonicalKey] {
			t.Errorf("bracketKeys[%q] = %q; canonical key not present in knownParams", bracketSpelling, canonicalKey)
		}
	}
}
