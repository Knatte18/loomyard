// razor.go reads a `.razor` file, which declares one component and names C# types in its markup and code.

package dotnetimpact

import (
	"path"
	"strings"
	"unicode"
)

// razorExtension is the extension of a Razor component file.
const razorExtension = ".razor"

// componentKind is the kind of the type a Razor component file declares.
const componentKind = "component"

// parseRazor reads the Razor source data of the file rel.
// The component is named by the file, and every word of the file counts as an identifier, those of its text included.
func parseRazor(rel string, data []byte) sourceFile {
	identifiers := map[string]bool{}
	for _, word := range strings.FieldsFunc(string(data), func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		identifiers[word] = true
	}
	return sourceFile{
		Rel:         rel,
		Identifiers: identifiers,
		Types:       []typeDecl{{Name: strings.TrimSuffix(path.Base(rel), razorExtension), Kind: componentKind}},
	}
}
