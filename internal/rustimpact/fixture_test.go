// fixture_test.go holds the row and path rules the derivation tests of every tier share.

package rustimpact_test

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// rustRow is the shipped rust row, whose tool paths and build configuration names the derivation reads.
var rustRow, _ = langtable.Shipped().Lookup("rust")

// testRules takes Markdown files as inert and Python files as another language's source.
var testRules = impactset.PathRules{
	Inert:   func(rel string) bool { return strings.HasSuffix(rel, ".md") },
	Foreign: func(rel string) bool { return strings.HasSuffix(rel, ".py") },
}
