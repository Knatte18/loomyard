// extract.go reads the tests of one source file, each with its skips, its assertions and its text.

package lostchecks

import (
	"regexp"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// testCase is one test of a source file, at the base or at the head of the change.
type testCase struct {
	path, name string
	// skips and assertions are the trimmed lines that hold one, in file order.
	// A skip over a group the test stands in is among its skips.
	skips, assertions []string
	// lines are the trimmed lines below the one that names the test.
	lines []string
	// words counts the words of the test's text after its name.
	words map[string]int
}

// wordPattern matches one word of a test's text.
var wordPattern = regexp.MustCompile(`[\p{L}\p{N}_]+`)

// readTests returns the tests of a source file in file order.
func readTests(path, source string, row langtable.Row) []*testCase {
	forms, syntax := row.TestForms, syntaxes[row.TestForms.Reader]
	masked := mask(source, syntax.literalAt)
	nameGroup := 2 * forms.Declaration.SubexpIndex(langtable.TestNameGroup)
	declarations := forms.Declaration.FindAllStringSubmatchIndex(masked, -1)

	var tests []*testCase
	// starts are the offsets of the tests' declarations, and reached is where the last test read ends.
	var starts []int
	reached := 0
	outside := []byte(masked)
	for i, declaration := range declarations {
		start, end := declaration[0], syntax.body.end(masked, declaration[0])
		if i+1 < len(declarations) {
			end = min(end, declarations[i+1][0])
		}
		// An end before the head's own would mean the body form does not fit the pattern's match.
		end = max(end, declaration[1])
		lead := max(syntax.body.lead(masked, start), reached)
		lead = min(lead, start)
		tests = append(tests, &testCase{
			path: path, name: source[declaration[nameGroup]:declaration[nameGroup+1]],
			skips:      matchingLines(source, masked, lead, end, forms.Skips),
			assertions: matchingLines(source, masked, start, end, forms.Assertions),
			lines:      trimmedLines(source[min(nextLine(source, declaration[1]), end):end]),
			words:      countWords(source[declaration[1]:end]),
		})
		starts = append(starts, start)
		for at := lead; at < end; at++ {
			if outside[at] != '\n' {
				outside[at] = ' '
			}
		}
		reached = end
	}

	for _, found := range matchingLineStarts(string(outside), 0, len(outside), forms.GroupSkips) {
		from, to := syntax.body.groupExtent(masked, found.match)
		for i, test := range tests {
			if from <= starts[i] && starts[i] < to {
				test.skips = append(test.skips, lineText(source, found.line))
			}
		}
	}
	return tests
}

// patternMatch is where a pattern first matches on a line, and where that line starts.
type patternMatch struct {
	match, line int
}

// matchingLineStarts returns the first match of patterns on each line of masked from byte from to byte to.
// The matches are in order of pattern, then of place.
func matchingLineStarts(masked string, from, to int, patterns []*regexp.Regexp) []patternMatch {
	var found []patternMatch
	seen := map[int]bool{}
	text := masked[from:to]
	for _, pattern := range patterns {
		for _, match := range pattern.FindAllStringIndex(text, -1) {
			// A pattern may match white space ahead of what it names, so the first other character decides the line.
			at := from + match[1] - len(strings.TrimLeft(text[match[0]:match[1]], " \t\r\n"))
			if line := lineStart(masked, at); !seen[line] {
				seen[line] = true
				found = append(found, patternMatch{match: at, line: line})
			}
		}
	}
	return found
}

// matchingLines returns the trimmed lines of source whose masked text one of patterns matches.
// It reads from byte from to byte to.
func matchingLines(source, masked string, from, to int, patterns []*regexp.Regexp) []string {
	var lines []string
	for _, found := range matchingLineStarts(masked, from, to, patterns) {
		lines = append(lines, lineText(source, found.line))
	}
	return lines
}

// lineText returns the trimmed line that starts at byte at of source.
func lineText(source string, at int) string {
	return strings.TrimSpace(source[at:nextLine(source, at)])
}

// trimmedLines returns the lines of text without their indentation and trailing comma, blank ones left out.
func trimmedLines(text string) []string {
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimRight(strings.TrimSpace(line), ","); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// countWords returns how often each word stands in text.
func countWords(text string) map[string]int {
	counts := map[string]int{}
	for _, word := range wordPattern.FindAllString(text, -1) {
		counts[word]++
	}
	return counts
}
