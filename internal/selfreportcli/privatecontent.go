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
	// continues reports whether a letter beside the name in a public text makes it a part of a longer word there.
	continues func(r rune) bool
	// oftenOrdinary is set when a name of one word is often an ordinary word.
	// Such a name counts only where no letter, digit, dash or underscore touches it.
	oftenOrdinary bool
}

// The kinds of names a report is searched for.
var (
	loginKind      = nameKind{"the user's login name", "write \"the user\"", isLetterOrDigit, false}
	repositoryKind = nameKind{"the name of the hub's repository", "write \"the repository\"", isLetterOrDigit, false}
	ownerKind      = nameKind{"the owner of the hub's repository", "write \"the owner\"", isLetterOrDigit, false}
	// A slug is part of a longer slug at a dash, which a name in a branch or directory name is not.
	slugKind = nameKind{"the slug of an entry on the hub's board", "write \"a run\" or \"an entry\"", isSlugRune, true}
)

// privateName is one name that identifies the user or the hub.
type privateName struct {
	kind nameKind
	// text is the name in lower case.
	text  string
	words wordedText
}

// privateNames collects names of several kinds, each text once.
type privateNames []privateName

// add adds the texts that hold a letter or a digit.
// A text that is there already, in any case, keeps its kind and gains the word starts of the new spelling.
func (n *privateNames) add(kind nameKind, texts ...string) {
	for _, text := range texts {
		if !strings.ContainsFunc(text, isLetterOrDigit) {
			continue
		}
		lowered := strings.ToLower(text)
		words := splitWords(text)
		held := slices.IndexFunc(*n, func(name privateName) bool { return name.text == lowered })
		if held < 0 {
			*n = append(*n, privateName{kind, lowered, words})
			continue
		}
		(*n)[held].words.addWordStarts(words)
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
// A name isPublic accepts is left out, and so is each place whose spelling of a name it accepts.
func findPrivate(parts []reportPart, home string, names privateNames, isPublic publicCheck) []contentFind {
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
		worded := splitWords(part.text)
		var kinds []nameKind
		kindLines := map[string][]int{}
		for _, name := range names {
			lines := nameLines(worded, name, isPublic)
			if len(lines) == 0 {
				continue
			}
			if kindLines[name.kind.name] == nil {
				kinds = append(kinds, name.kind)
			}
			kindLines[name.kind.name] = append(kindLines[name.kind.name], lines...)
		}
		for _, kind := range kinds {
			lines := kindLines[kind.name]
			slices.Sort(lines)
			finds = append(finds, contentFind{kind: kind.name, place: part.at(lines), rewrite: kind.rewrite})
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

// nameLines returns the line of each place where text holds name, in any spelling isPublic does not accept.
// It returns none for a name isPublic accepts.
func nameLines(text wordedText, name privateName, isPublic publicCheck) []int {
	places := text.placesOf(name.words)
	if name.kind.oftenOrdinary && name.words.isOneWord() {
		places = slices.DeleteFunc(places, func(at place) bool { return text.widened(at) != at })
	}
	if len(places) == 0 || isPublic(name.text, name.kind.continues) {
		return nil
	}
	var starts []int
	for _, at := range places {
		// The whole word around the name decides, so that a public word holding a name's words does not free the name.
		spelling := text.widened(at)
		if !isPublic(text.text[spelling.start:spelling.end], isSlugRune) {
			starts = append(starts, at.start)
		}
	}
	return linesOf(text.text, starts)
}

// holdsWord reports whether word stands in text with no rune beside it that continues accepts.
func holdsWord(text, word string, continues func(r rune) bool) bool {
	for offset := 0; ; {
		index := strings.Index(text[offset:], word)
		if index < 0 {
			return false
		}
		start := offset + index
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[start+len(word):])
		if !continues(before) && !continues(after) {
			return true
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
