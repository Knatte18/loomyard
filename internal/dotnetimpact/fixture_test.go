// fixture_test.go holds the C# tree and expectations the derivation tests of every tier share.

package dotnetimpact

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// treeDir is the tier directory the shared tree sits under.
const treeDir = "cs"

// csTree returns a small C# tree.
// It holds a library, and a test project with one fixture naming the library's type and one naming nothing.
// It also holds files outside the tier directory.
func csTree() map[string]string {
	return map[string]string{
		"cs/Lib/Lib.csproj":             "<Project />",
		"cs/Lib/Circle.cs":              "namespace Lib; public class Circle { }",
		"cs/Lib.Tests/Lib.Tests.csproj": "<Project />",
		"cs/Lib.Tests/CircleTests.cs":   "namespace Lib.Tests; [TestFixture] public class CircleTests { [Test] public void M() { new Circle(); } }",
		"cs/Lib.Tests/OtherTests.cs":    "namespace Lib.Tests; [TestFixture] public class OtherTests { [Test] public void M() { } }",
		"cs/appsettings.json":           "{}",
		"docs/readme.md":                "docs",
		"notes.txt":                     "class Notes { }",
	}
}

// emptyProjects returns the texts of project files at paths that say nothing.
func emptyProjects(paths ...string) projectTexts {
	texts := projectTexts{}
	for _, project := range paths {
		texts[project] = []byte("<Project />")
	}
	return texts
}

// circleScope returns the Scope of a change to Circle in the shared tree.
func circleScope() Scope {
	return Scope{Projects: []Project{{
		Path:  "Lib.Tests/Lib.Tests.csproj",
		Terms: []string{"FullyQualifiedName~Lib.Tests.CircleTests"},
	}}}
}

// inUTF16 returns the bytes of text in UTF-16 of the given byte order, after its byte order mark.
func inUTF16(text string, order binary.AppendByteOrder) string {
	data := order.AppendUint16(nil, 0xFEFF)
	for _, unit := range utf16.Encode([]rune(text)) {
		data = order.AppendUint16(data, unit)
	}
	return string(data)
}

// isMarkdown reports whether rel is a Markdown file, which the tests treat as inert.
func isMarkdown(rel string) bool {
	return strings.HasSuffix(rel, ".md")
}
