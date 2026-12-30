// computedrm.go holds the pattern the computed-path rm deny matches.
// It also holds how the pattern's scan reads the quoting of rm's arguments in each place a command can stand.

package shellguard

// rmReading is how the computed-path rm scan reads the quoting of rm's arguments in one scope, as JSON encodes it.
type rmReading struct {
	// wholeStrings matches one closed quoted string, as an alternation body.
	wholeStrings string
	// expandingOpen matches the opening of a quoted string the shell expands inside, and the characters inside it so far.
	expandingOpen string
	// escapedJSON is the characters of a JSON escape pair that a shell backslash may precede, in bracket syntax.
	escapedJSON string
}

// The openings of a double-quoted string and the characters inside it, as rm's scan reads them.
// A backslash escape of the shell is one unit, so an escaped quote leaves the string open.
const (
	// rmTopLevelStringOpenPattern reads a string at the top level.
	rmTopLevelStringOpenPattern = `\\"([^"\\]|\\[^"\\]|\\\\([^"\\]|\\[^u]))*`
	// rmSingleQuotedScriptStringOpenPattern reads a string in a single-quoted shell -c script, which any single quote closes.
	rmSingleQuotedScriptStringOpenPattern = `\\"([^"\\']|\\[^"\\]|\\\\([^"\\']|\\[^u]))*`
	// rmDoubleQuotedScriptStringOpenPattern reads a string in a double-quoted shell -c script, which escaped quotes delimit.
	rmDoubleQuotedScriptStringOpenPattern = `\\\\\\"([^"\\]|\\[^"\\]|\\\\[^"\\]|\\\\\\\\([^"\\]|\\\\[^"\\]|\\\\\\\\|\\\\\\"))*`
)

// The readings of rm's arguments at the top level, in a single-quoted shell -c script and in a double-quoted one.
// In a double-quoted script the outer shell expands inside a single-quoted string of the script too.
var (
	rmTopLevelReading = rmReading{
		wholeStrings:  `'[^']*'|` + rmTopLevelStringOpenPattern + `\\"`,
		expandingOpen: rmTopLevelStringOpenPattern,
		escapedJSON:   `\\"n`,
	}
	rmSingleQuotedScriptReading = rmReading{
		wholeStrings:  rmSingleQuotedScriptStringOpenPattern + `\\"`,
		expandingOpen: rmSingleQuotedScriptStringOpenPattern,
		escapedJSON:   `\\"n`,
	}
	rmDoubleQuotedScriptReading = rmReading{
		wholeStrings:  `'[^'"]*'|` + rmDoubleQuotedScriptStringOpenPattern + `\\\\\\"`,
		expandingOpen: rmDoubleQuotedScriptStringOpenPattern + `|'[^'"]*`,
		escapedJSON:   `\\n`,
	}
)

// computedRmPattern matches an rm whose own arguments hold an expansion.
// The rm stands in command position of the raw PreToolUse payload JSON.
// Its scan stops at an unquoted separator, at a newline no backslash continues, or at the scope's end.
// The expansion may stand outside quotes or inside a string the shell expands in.
var computedRmPattern = lazyCommandRowPattern(func(scope shellScope) string {
	// A redirect such as >& or &> holds a separator character that ends no command.
	units := `[^;&|\\'"` + scope.closing + `]|[<>]&|>\||&>|\\[^n"\\]|\\\\([^"\\` + scope.closing + `]|\\[` + scope.rm.escapedJSON + `])|` + scope.rm.wholeStrings
	return `rm[[:space:]](` + units + `)*(` + scope.rm.expandingOpen + `)?(\\\\)?(` + shellExpansionPattern + `)`
})

// shellExpansionPattern is the grep -E pattern matching a command substitution or a shell variable expansion.
// A substitution is $( or a backtick, and an expansion is $ followed by a letter, a digit, _, {, @ or *.
// The @ and * take in the positional parameters $@ and $*; the special parameters $$, $?, $# and $! are not matched.
const shellExpansionPattern = "[$][A-Za-z0-9_{@*(]|`"
