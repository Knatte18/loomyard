// embeddirective.go reads the patterns of `//go:embed` directives and matches files against them.

package impactset

import (
	"path"
	"slices"
	"strconv"
	"strings"
)

// goEmbedDirective opens the comment line that names the files a Go package embeds.
// A space or a tab separates it from its patterns.
const goEmbedDirective = "//go:embed"

// EmbedPattern is one pattern of an embed directive.
type EmbedPattern struct {
	// glob is the pattern, unquoted and without its `all:` prefix.
	glob string
	// all is whether the pattern carried the `all:` prefix.
	// Such a pattern embeds the files of a directory whose names open with a dot or an underscore too.
	all bool
}

// EmbedPatterns returns the patterns of every embed directive in the Go source.
// It reads a directive's arguments as Go does:
// a double-quoted or backtick-quoted argument runs to its closing quote, and any other argument ends at whitespace.
// An argument with a malformed quote ends the directive's patterns.
func EmbedPatterns(source []byte) []EmbedPattern {
	var patterns []EmbedPattern
	for line := range strings.Lines(string(source)) {
		rest, found := strings.CutPrefix(strings.TrimSpace(line), goEmbedDirective)
		if !found || rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
			continue
		}
		for rest = strings.TrimLeft(rest, " \t"); rest != ""; rest = strings.TrimLeft(rest, " \t") {
			var field string
			if rest[0] == '"' || rest[0] == '`' {
				quoted, err := strconv.QuotedPrefix(rest)
				if err == nil {
					field, err = strconv.Unquote(quoted)
				}
				if err != nil {
					break
				}
				rest = rest[len(quoted):]
			} else {
				end := strings.IndexAny(rest, " \t")
				if end < 0 {
					end = len(rest)
				}
				field, rest = rest[:end], rest[end:]
			}
			glob, all := strings.CutPrefix(field, "all:")
			patterns = append(patterns, EmbedPattern{glob: glob, all: all})
		}
	}
	return patterns
}

// Matches reports whether the pattern matches below, or a directory below lies under.
// below is a slash path relative to the directory of the Go file that holds the directive.
// A directory's subtree leaves out the names that open with a dot or an underscore, unless the pattern carries `all:`.
// A malformed pattern matches nothing, since the build that reads it fails anyway.
func (p EmbedPattern) Matches(below string) bool {
	for candidate := below; candidate != "."; candidate = path.Dir(candidate) {
		if matched, _ := path.Match(p.glob, candidate); !matched {
			continue
		}
		if candidate == below || p.all {
			return true
		}
		inside := strings.Split(strings.TrimPrefix(below, candidate+"/"), "/")
		if !slices.ContainsFunc(inside, func(name string) bool { return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") }) {
			return true
		}
	}
	return false
}
