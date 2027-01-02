// lostchecks.go compares the tests of a change's files before and after it and reports the checks it took away.

package lostchecks

import (
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// File is one changed file by its slash-separated repository-relative path, with its text on both sides of the change.
// The text is empty on a side where the file does not exist, so a renamed file is two files.
type File struct {
	Path       string
	Base, Head string
}

// LostTest is a test the change removed and holds nowhere else.
type LostTest struct {
	Test string `json:"test"`
	Path string `json:"path"`
	// Named reports whether a trailer names the test or its file.
	Named bool `json:"named"`
}

// NewSkip is a skip the change put on a test that stood before it.
type NewSkip struct {
	// Test and Path are the test's at the head.
	Test string `json:"test"`
	Path string `json:"path"`
	// Skip is the source line that skips the test.
	Skip string `json:"skip"`
	// Named reports whether a trailer names the test or its file.
	Named bool `json:"named"`
}

// Relation says how a test that left its place lives on.
type Relation string

const (
	// Moved is a test of the same name in another file.
	Moved Relation = "moved"
	// Renamed is a test of another name that reads much like it.
	Renamed Relation = "renamed"
	// Carried is a test that gained most of the lines only the old one held.
	Carried Relation = "carried"
	// Replaced is a test whose name its file holds more than once and that reads little like the one now under it.
	Replaced Relation = "replaced"
)

// KeptTest is a test that left its place but is not lost, with the test that holds its checks now.
type KeptTest struct {
	Test     string   `json:"test"`
	Path     string   `json:"path"`
	Relation Relation `json:"relation"`
	NowTest  string   `json:"now_test"`
	NowPath  string   `json:"now_path"`
}

// DroppedAssertion is an assertion line that a test which lives on no longer holds.
type DroppedAssertion struct {
	// Test and Path are the test's at the base.
	Test      string `json:"test"`
	Path      string `json:"path"`
	Assertion string `json:"assertion"`
}

// Report lists what a change took away from the tests, each list in the order of the change's files.
type Report struct {
	LostTests         []LostTest         `json:"lost_tests"`
	NewSkips          []NewSkip          `json:"new_skips"`
	KeptTests         []KeptTest         `json:"kept_tests"`
	DroppedAssertions []DroppedAssertion `json:"dropped_assertions"`
}

// Unnamed returns the lost tests and the new skips that no trailer names.
func (r Report) Unnamed() ([]LostTest, []NewSkip) {
	tests := slices.DeleteFunc(slices.Clone(r.LostTests), func(lost LostTest) bool { return lost.Named })
	skips := slices.DeleteFunc(slices.Clone(r.NewSkips), func(skip NewSkip) bool { return skip.Named })
	return tests, skips
}

// MayHoldTests reports whether p, a slash-separated repository-relative path, is a file whose tests Compare reads.
func MayHoldTests(table langtable.Table, p string) bool {
	_, ok := testRow(table, p)
	return ok
}

// testRow returns the row whose tests the file at p may hold, and whether there is one.
// A file in a fixture directory of any language holds none, since no runner runs it.
// Neither does a file in a directory its own language's tools write to.
func testRow(table langtable.Table, p string) (langtable.Row, bool) {
	folders := strings.Split(path.Dir(p), "/")
	inFolder := func(folder string) bool { return slices.Contains(folders, folder) }
	rows := table.Rows()
	for _, row := range rows {
		if slices.ContainsFunc(row.Files.FixtureDirs, inFolder) {
			return langtable.Row{}, false
		}
	}
	for _, row := range rows {
		if row.MayHoldTests(p) {
			return row, !slices.ContainsFunc(row.Files.ToolPaths, inFolder)
		}
	}
	return langtable.Row{}, false
}

// Compare returns the checks that the change of files took away, judged by the language table.
// Each of trailers is a commit trailer line, `<key>: <test or file> — <further text>`, naming what the change gave up.
func Compare(table langtable.Table, files []File, trailers []string) Report {
	var base, head []*testCase
	for _, file := range files {
		row, ok := testRow(table, file.Path)
		if !ok {
			continue
		}
		base = append(base, readTests(file.Path, file.Base, row)...)
		head = append(head, readTests(file.Path, file.Head, row)...)
	}
	pairs := pairTests(base, head)
	carrying := newCarriers(base, head, pairs)
	naming := newNaming(trailers, slices.Concat(base, head))
	repeated := repeatedNames(base, head)

	// Empty lists, not nil ones, so that a printed report shows each list.
	report := Report{LostTests: []LostTest{}, NewSkips: []NewSkip{}, KeptTests: []KeptTest{}, DroppedAssertions: []DroppedAssertion{}}
	var kept []*testCase
	// carried maps each head test to the skips of the tests it carries.
	carried := map[*testCase][]string{}
	for _, test := range base {
		now, relation := pairs.headOf[test], Renamed
		if now == nil {
			now, relation = carrying.carrierOf(test), Carried
		} else if now.name == test.name {
			relation = Moved
		}
		if now == nil {
			report.LostTests = append(report.LostTests, LostTest{Test: test.name, Path: test.path, Named: naming.isNamed(test)})
			continue
		}
		kept = append(kept, test)
		if pairs.headOf[test] == nil {
			carried[now] = append(carried[now], test.skips...)
		}
		inPlace := now.name == test.name && now.path == test.path
		if inPlace {
			relation = Replaced
		}
		if !inPlace || repeated[testName{test.path, test.name}] && likeness(test.words, now.words) < movedLikeness {
			report.KeptTests = append(report.KeptTests, KeptTest{Test: test.name, Path: test.path, Relation: relation, NowTest: now.name, NowPath: now.path})
		}
	}
	report.NewSkips = append(report.NewSkips, newSkips(head, carried, pairs, naming)...)
	report.DroppedAssertions = append(report.DroppedAssertions, droppedAssertions(head, kept, pairs)...)
	return report
}

// testName is a test's name in one file.
type testName struct{ path, name string }

// repeatedNames returns the names that a file holds more than once among base or among head.
func repeatedNames(base, head []*testCase) map[testName]bool {
	repeated := map[testName]bool{}
	for _, tests := range [][]*testCase{base, head} {
		seen := map[testName]bool{}
		for _, test := range tests {
			name := testName{test.path, test.name}
			repeated[name] = repeated[name] || seen[name]
			seen[name] = true
		}
	}
	return repeated
}

// newSkips returns the skips that tests paired with one of the base gained.
// carried maps a head test to the skips of the tests whose lines it took over.
// Such a skip came along with its code, so it makes no skip of the same text new on that test.
func newSkips(head []*testCase, carried map[*testCase][]string, pairs pairing, naming naming) []NewSkip {
	var found []NewSkip
	for _, test := range head {
		before := pairs.baseOf[test]
		if before == nil {
			continue
		}
		more := len(test.skips) - len(before.skips)
		if more <= 0 {
			continue
		}
		gained := without(test.skips, before.skips)
		unexplained := without(gained, carried[test])
		if more <= len(gained)-len(unexplained) {
			continue
		}
		for _, skip := range unexplained {
			found = append(found, NewSkip{Test: test.name, Path: test.path, Skip: skip, Named: naming.isNamed(test) || naming.isNamed(before)})
		}
	}
	return found
}

// droppedAssertions returns the assertion lines of the kept tests that no test of the change took over.
func droppedAssertions(head, kept []*testCase, pairs pairing) []DroppedAssertion {
	var gained []string
	for _, test := range head {
		if before := pairs.baseOf[test]; before != nil {
			gained = append(gained, without(test.assertions, before.assertions)...)
		} else {
			gained = append(gained, test.assertions...)
		}
	}
	var dropped []DroppedAssertion
	for _, test := range kept {
		missing := test.assertions
		if now := pairs.headOf[test]; now != nil {
			missing = without(missing, now.assertions)
		}
		gone := without(missing, gained)
		gained = without(gained, missing)
		for _, assertion := range gone {
			dropped = append(dropped, DroppedAssertion{Test: test.name, Path: test.path, Assertion: assertion})
		}
	}
	return dropped
}

// without returns the lines left of lines when each of taken removes one equal line.
func without(lines, taken []string) []string {
	counts := map[string]int{}
	for _, line := range taken {
		counts[line]++
	}
	var left []string
	for _, line := range lines {
		if counts[line] > 0 {
			counts[line]--
			continue
		}
		left = append(left, line)
	}
	return left
}

// trailerSeparators are the dashes that may stand between the fields of a trailer.
var trailerSeparators = []string{" — ", " – ", " -- ", " - "}

// trailerQuotes are the characters that may stand around a name in a trailer.
const trailerQuotes = "`\"'"

// trailerJoints are what may stand between two names, or a name and a path, in the first field of a trailer.
var trailerJoints = []string{", ", " and ", " in ", "::"}

// naming tells which tests a change's trailers name.
type naming struct {
	trailers []string
	// names are the names of the tests of each file, at the base and at the head.
	names map[string][]string
}

// newNaming returns the naming of trailers for a change whose files hold tests.
func newNaming(trailers []string, tests []*testCase) naming {
	found := naming{trailers: trailers, names: map[string][]string{}}
	for _, test := range tests {
		found.names[test.path] = append(found.names[test.path], test.name)
	}
	return found
}

// isNamed reports whether a trailer names test in its first field:
// by the test's name, or by the path of its file when the field names none of that file's tests.
func (n naming) isNamed(test *testCase) bool {
	return slices.ContainsFunc(n.trailers, func(trailer string) bool {
		_, text, _ := strings.Cut(trailer, ":")
		text = strings.TrimSpace(text)
		field := text
		for _, separator := range trailerSeparators {
			field, _, _ = strings.Cut(field, separator)
		}
		value := strings.Trim(text, trailerQuotes)
		if n.namesTest(value, field, test.name) {
			return true
		}
		// A path is no end of a longer path.
		return holdsWhole(field, test.path, "/") &&
			!slices.ContainsFunc(n.names[test.path], func(name string) bool { return n.namesTest(value, field, name) })
	})
}

// namesTest reports whether the trailer of value, whose first field is field, names the test of name:
// in quotes inside the field, or else as the whole field or one of the pieces the field joins.
// A trailer that spells a longer test name holding name names name in quotes alone.
func (n naming) namesTest(value, field, name string) bool {
	if name == "" {
		return false
	}
	for _, quote := range trailerQuotes {
		if strings.Contains(field, string(quote)+name+string(quote)) {
			return true
		}
	}
	if n.spellsLongerName(value, field, name) {
		return false
	}
	// The name of a test written as text may hold a separator itself, so it is read from value and not from field.
	if rest, ok := strings.CutPrefix(value, name); ok {
		if rest != "" && strings.ContainsRune(trailerQuotes, rune(rest[0])) {
			rest = rest[1:]
		}
		if rest == "" || slices.ContainsFunc(trailerSeparators, func(separator string) bool { return strings.HasPrefix(rest, separator) }) {
			return true
		}
	}
	pieces := []string{field}
	for _, joint := range trailerJoints {
		var split []string
		for _, piece := range pieces {
			split = append(split, strings.Split(piece, joint)...)
		}
		pieces = split
	}
	return slices.ContainsFunc(pieces, func(piece string) bool { return strings.Trim(piece, trailerQuotes+" ") == name })
}

// spellsLongerName reports whether a trailer's value or first field spells a test name that holds name as a whole part.
func (n naming) spellsLongerName(value, field, name string) bool {
	for _, names := range n.names {
		for _, longer := range names {
			if longer != name && holdsWhole(longer, name, "") && (strings.HasPrefix(value, longer) || holdsWhole(field, longer, "")) {
				return true
			}
		}
	}
	return false
}

// holdsWhole reports whether text holds phrase between no word characters and after none of the characters of barred.
func holdsWhole(text, phrase, barred string) bool {
	isWord := func(char rune) bool { return char == '_' || unicode.IsLetter(char) || unicode.IsDigit(char) }
	for from := 0; ; {
		at := strings.Index(text[from:], phrase)
		if at < 0 {
			return false
		}
		at += from
		before, _ := utf8.DecodeLastRuneInString(text[:at])
		after, _ := utf8.DecodeRuneInString(text[at+len(phrase):])
		if !isWord(before) && !strings.ContainsRune(barred, before) && !isWord(after) {
			return true
		}
		from = at + 1
	}
}
