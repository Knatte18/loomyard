// privatecontent.go finds private content of a known form in the texts of a report:
// secrets, paths in a home directory, and names that identify the user or the hub.
// It reads nothing but what it is given.

package selfreportcli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/secretform"
)

// maxListedLines is how many lines one find lists before it only says that there are more.
const maxListedLines = 10

// reportPart is one text of a report, with the words that name its place to the reporter.
type reportPart struct {
	place string
	text  string
}

// contentFind is private content of one kind in one part of a report.
// It never holds the content itself.
type contentFind struct {
	kind string
	// place names the part, and the lines when the part has several.
	place string
	// rewrite says what to write instead.
	rewrite string
	secret  bool
}

// describe returns the find as one phrase, with what to write instead.
func (f contentFind) describe() string {
	return fmt.Sprintf("%s: %s (%s)", f.place, f.kind, f.rewrite)
}

// nameKind is a kind of name that identifies the user or the hub.
type nameKind struct {
	name    string
	rewrite string
	// continues reports whether a letter beside a match makes it a part of a longer word.
	continues func(r rune) bool
}

// The kinds of names a report is searched for.
var (
	loginKind      = nameKind{"the user's login name", "write \"the user\"", isLetterOrDigit}
	repositoryKind = nameKind{"the name of the hub's repository", "write \"the repository\"", isLetterOrDigit}
	ownerKind      = nameKind{"the owner of the hub's repository", "write \"the owner\"", isLetterOrDigit}
	// A slug is part of a longer slug at a dash, which a name in a branch or directory name is not.
	slugKind = nameKind{"the slug of an entry on the hub's board", "write \"a run\" or \"an entry\"", isSlugRune}
)

// privateName is one name that identifies the user or the hub, in lower case.
type privateName struct {
	kind nameKind
	text string
}

// privateNames collects names of several kinds, each text once.
type privateNames []privateName

// add adds the texts that hold a letter or a digit and are not there yet.
func (n *privateNames) add(kind nameKind, texts ...string) {
	for _, text := range texts {
		text = strings.ToLower(text)
		held := slices.ContainsFunc(*n, func(name privateName) bool { return name.text == text })
		if !held && strings.ContainsFunc(text, isLetterOrDigit) {
			*n = append(*n, privateName{kind, text})
		}
	}
}

// homePathPattern matches the start of a path in some user's home directory.
// A placeholder such as /home/<user> is no match.
var homePathPattern = func() *regexp.Regexp {
	const (
		// before keeps a match from starting inside a longer path, such as src/home/page.go.
		before = `(?:^|[^\p{L}\p{N}_.~/\\-]|//)`
		name   = "[^\\s/\\\\<>\"'`|:*?(){}\\[\\]$,;]*[\\p{L}\\p{N}]"
	)
	return regexp.MustCompile(`(?m)` + before + `(?:(?:/var)?/home|/root|/Users|(?:/mnt)?/[a-z]/Users|~)/` + name +
		`|\$(?:HOME|\{HOME\})/` + name +
		`|(?i:[a-z]:(?:\\+|/)Users(?:\\+|/))` + name)
}()

// findPrivate returns the private content of parts, in the order of the parts.
// home is the user's home directory.
// A name isPublic accepts is left out.
func findPrivate(parts []reportPart, home string, names privateNames, isPublic func(privateName) bool) []contentFind {
	var finds []contentFind
	for _, part := range parts {
		var secretForms []string
		secretLines := map[string][]int{}
		for _, match := range secretform.Find(part.text) {
			if secretLines[match.Form] == nil {
				secretForms = append(secretForms, match.Form)
			}
			secretLines[match.Form] = append(secretLines[match.Form], match.Line)
		}
		for _, form := range secretForms {
			finds = append(finds, contentFind{
				kind: "a secret, " + form, place: part.at(secretLines[form]), rewrite: "remove it", secret: true,
			})
		}
		if lines := homePathLines(part.text, home); len(lines) > 0 {
			finds = append(finds, contentFind{
				kind: "a path in a home directory", place: part.at(lines), rewrite: "leave the path out",
			})
		}
		lowered := strings.ToLower(part.text)
		for _, name := range names {
			lines := wordLines(lowered, name.text, name.kind.continues)
			if len(lines) > 0 && !isPublic(name) {
				finds = append(finds, contentFind{kind: name.kind.name, place: part.at(lines), rewrite: name.kind.rewrite})
			}
		}
	}
	return finds
}

// at returns the place of a find on lines, counted from zero in ascending order.
func (p reportPart) at(lines []int) string {
	if !strings.Contains(p.text, "\n") {
		return p.place
	}
	var numbers []string
	for _, line := range slices.Compact(slices.Clone(lines)) {
		if len(numbers) == maxListedLines {
			numbers = append(numbers, "and more")
			break
		}
		numbers = append(numbers, strconv.Itoa(line+1))
	}
	return p.place + " line " + strings.Join(numbers, ", ")
}

// homePathLines returns the line of each path in text that is in home or in another user's home directory.
func homePathLines(text, home string) []int {
	var starts []int
	for _, span := range homePathPattern.FindAllStringIndex(text, -1) {
		// The end of a match is on the path's own line, while its start may be the line break before it.
		starts = append(starts, span[1])
	}
	// A home directly below the root, such as /root, is also the end of ordinary paths.
	if strings.Count(filepath.ToSlash(home), "/") > 1 {
		for offset := 0; ; {
			index := strings.Index(text[offset:], home)
			if index < 0 {
				break
			}
			offset += index + len(home)
			if next, _ := utf8.DecodeRuneInString(text[offset:]); !isLetterOrDigit(next) {
				starts = append(starts, offset)
			}
		}
	}
	slices.Sort(starts)
	return linesOf(text, starts)
}

// wordLines returns the line of each place in text where word stands with no rune beside it that continues accepts.
func wordLines(text, word string, continues func(r rune) bool) []int {
	var starts []int
	for offset := 0; ; {
		index := strings.Index(text[offset:], word)
		if index < 0 {
			return linesOf(text, starts)
		}
		start := offset + index
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[start+len(word):])
		if !continues(before) && !continues(after) {
			starts = append(starts, start)
		}
		_, width := utf8.DecodeRuneInString(text[start:])
		offset = start + width
	}
}

// linesOf returns, for each of the ascending offsets in text, the number of lines before its own.
func linesOf(text string, offsets []int) []int {
	lines := make([]int, 0, len(offsets))
	line, counted := 0, 0
	for _, offset := range offsets {
		line += strings.Count(text[counted:offset], "\n")
		counted = offset
		lines = append(lines, line)
	}
	return lines
}

// isLetterOrDigit reports whether r is a letter or a digit.
func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// isSlugRune reports whether r can continue a slug: a letter, a digit, a dash or an underscore.
func isSlugRune(r rune) bool { return isLetterOrDigit(r) || r == '-' || r == '_' }

// repositoryNames returns the repository a remote URL names, and the owners above it, such as nested groups.
// The URL of a repository on this machine names no owner.
func repositoryNames(url string) (owners []string, repository string) {
	path := strings.TrimSuffix(strings.TrimRight(url, `/\`), ".git")
	local := true
	if scheme, rest, found := strings.Cut(path, "://"); found {
		local = scheme == "file"
		_, path, _ = strings.Cut(rest, "/")
	} else if host, rest, found := strings.Cut(path, ":"); found && len(host) > 1 && !strings.Contains(host, "/") {
		// A one-letter host is a Windows drive.
		local, path = false, rest
	}
	segments := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
	if len(segments) == 0 {
		return nil, ""
	}
	repository = segments[len(segments)-1]
	if local {
		return nil, repository
	}
	return segments[:len(segments)-1], repository
}
