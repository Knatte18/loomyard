// sourcefiles.go builds the pattern of the source file extensions the shell guard refuses a shell write to,
// from the shell guard extensions of every language row and the language-neutral ones.

package shellguard

import (
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// languageNeutralExtensions are the extensions of the sources the shell guard refuses a shell write to in every hub.
// They are markdown, YAML, TOML and shell sources, written as regular expression alternatives.
var languageNeutralExtensions = []string{"md", "ya?ml", "toml", "sh", "ps1"}

// sourceFilePattern matches a file path word ending in a source file's extension, followed by a word end.
// The word may open with a quote, and a quoted path that holds a space is no match.
// It names the shell guard extensions of every language row and the language-neutral ones;
// such a scratch file is written with Write.
// A .json, .txt or .log target passes, so command output captured into a scratch file of such a type is not refused.
var sourceFilePattern = sync.OnceValue(func() string { return sourceFilePatternOf(langtable.Shipped()) })

// sourceFilePatternOf returns the source file pattern over the shell guard extensions of every row of languages.
func sourceFilePatternOf(languages langtable.Table) string {
	var alternatives []string
	for _, row := range languages.Rows() {
		for _, extension := range row.Files.ShellGuardExtensions {
			// An extension holds only lowercase letters and digits after its dot, so it needs no escaping.
			alternatives = append(alternatives, strings.TrimPrefix(extension, "."))
		}
	}
	alternatives = append(alternatives, languageNeutralExtensions...)
	return `(\\"|')?[^[:space:]"\\;&|()<>'` + "`" + `]*\.(` + strings.Join(alternatives, "|") + `)([^A-Za-z0-9_./-]|$)`
}
