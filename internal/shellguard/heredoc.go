// heredoc.go holds the patterns that read a heredoc, its delimiter word and its closing line in the raw payload JSON.

package shellguard

import "strings"

// heredocBodyLinePattern matches one line of a heredoc body as JSON encodes it, through its JSON-escaped newline.
// The line holds any characters but the JSON string's closing quote, so the match stays inside the command.
const heredocBodyLinePattern = `([^"\\]|\\[^n])*\\n`

// heredocDelimiterWords are the delimiter words whose closing line is tied to the operator's word.
// grep -E has no backreference, so a word is tied only by being listed here.
// Each word must be letters only.
var heredocDelimiterWords = []string{"EOF", "END", "EOT", "PY"}

// heredocBodyLineOtherThan returns a grep -E pattern for a heredoc body line that is not word alone after optional tabs.
// The line is read as JSON encodes it, through its JSON-escaped newline.
// word must hold only letters.
func heredocBodyLineOtherThan(word string) string {
	const unit = `([^"\\]|\\[^n])`
	rest := unit + `+`
	for i := len(word) - 1; i >= 0; i-- {
		letter := word[i : i+1]
		escape := `\\[^n]`
		// A JSON-escaped tab ahead of the first letter belongs to the leading tabs.
		if i == 0 {
			escape = `\\[^nt]`
		}
		// The line may end here: it is blank or stops short of word.
		rest = `([^"\\` + letter + `]` + unit + `*|` + escape + unit + `*|` + letter + rest + `)?`
	}
	return `(\\t)*` + rest + `\\n`
}

// closedHeredocPattern returns a grep -E pattern matching one heredoc from its operator through its closing line.
// The match runs through the newline that ends the closing line.
// The delimiter word may be bare, quoted or backslash-escaped.
// For a word of the closed set of common ones, such as EOF, the closing line is that word alone, after any tabs.
// No earlier line closes such a body.
// Any other word must not open with a digit or a dash.
// For such a word any line holding a bare word alone may close the body.
// A second heredoc operator on the operator's line is no match.
func closedHeredocPattern() string {
	const operator = `<<-?([[:space:]]|\\t)*('|\\"|\\\\)?`
	const lineRest = `('|\\")?(([[:space:];&|)>]|\\t)` + shellLineUnitPattern + `*)?\\n`
	alternatives := make([]string, 0, len(heredocDelimiterWords)+1)
	for _, word := range heredocDelimiterWords {
		alternatives = append(alternatives, word+lineRest+`(`+heredocBodyLineOtherThan(word)+`)*(\\t)*`+word+`\\n`)
	}
	// A digit opening the word is excluded so an arithmetic shift such as 1<<2 is no operator.
	// A dash is excluded so the dash of <<- never opens the word.
	otherWord := notWordFrom(`[:space:]`+unquotedWordBreakers, heredocDelimiterWords, "0-9-")
	alternatives = append(alternatives, otherWord+lineRest+`(`+heredocBodyLinePattern+`)*(\\t)*[A-Za-z0-9_.-]+\\n`)
	return operator + `(` + strings.Join(alternatives, "|") + `)`
}

// afterClosedHeredocsPattern returns a grep -E prefix matching the payload through one or more closed heredocs.
// Each heredoc body is skipped.
// The prefix ends in command position at the top level:
// at the line after the last closing line, or at a separator reached from that line.
func afterClosedHeredocsPattern() string {
	return commandFieldPattern + `(` + shellUnitPattern + `*` + closedHeredocPattern() + `)+` + topLevelReachPattern
}
