// fixture_test.go holds the row and inert predicate the derivation tests of every tier share.

package rustimpact_test

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// rustRow is the shipped rust row, whose tool paths and build configuration names the derivation reads.
var rustRow, _ = langtable.Shipped().Lookup("rust")

// isMarkdown reports whether rel is a Markdown file, the inert predicate of the tests.
func isMarkdown(rel string) bool {
	return strings.HasSuffix(rel, ".md")
}
