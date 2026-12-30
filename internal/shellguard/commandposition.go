// commandposition.go holds the patterns that read a shell command in the raw payload JSON up to a command word.
// They read quoting, comments, closed heredocs, the script of a shell -c and what may stand before a command word.

package shellguard

import (
	"strings"
	"sync"
)

// commandFieldPattern matches the opening of the "command" key's string value in the raw PreToolUse payload JSON.
const commandFieldPattern = `"command"[[:space:]]*:[[:space:]]*"`

// doubleQuotedOpenPattern matches the opening of a shell double-quoted string.
// It matches the JSON-escaped double quote and the characters inside the string so far.
// A shell backslash and the character after it are one of them, so an escaped double quote leaves the string open.
const doubleQuotedOpenPattern = `\\"([^"\\]|\\([^"\\]|\\([^"\\]|\\.)))*`

// escapedCharacterPattern matches a shell backslash outside quotes and the character after it.
const escapedCharacterPattern = `\\\\([^"\\]|\\.)`

// commentPattern matches a shell comment up to its line's end.
const commentPattern = `#([^"\\]|\\[^n])*`

// wordBreakUnitPattern matches one unquoted character that ends a word, as JSON encodes it, a newline included.
// A # right after one opens a comment.
const wordBreakUnitPattern = "[[:space:];&|()>`]" + `|\\[^"\\]`

// wordCharacterPattern matches one unquoted character of a word, bar a #.
const wordCharacterPattern = "[^[:space:];&|()>`" + `"\\'<#]`

// lessThanUnitPattern matches a < that opens no heredoc and no process substitution, and the character after it.
const lessThanUnitPattern = `<([[:space:]]|[^<"\\'([:space:]]#*)`

// shellUnitPattern matches one unit of a shell command as JSON encodes it, outside any quoting:
// an unquoted character, an escaped one, a single-quoted string, a double-quoted string, a comment with its newline,
// or a < that opens no heredoc and no process substitution.
// A # inside a word belongs to the unit before it.
// A heredoc operator and the JSON string's closing quote match no unit, so a run of units stops before them.
const shellUnitPattern = `(` + wordBreakUnitPattern + `|` + unbrokenUnitPattern + `)`

// unbrokenUnitPattern matches what shellUnitPattern matches bar a character that ends a word, as an alternation body.
const unbrokenUnitPattern = `(` + wordCharacterPattern + `|'[^']*'|` + doubleQuotedOpenPattern + `\\"|` + escapedCharacterPattern + `)#*|` +
	lessThanUnitPattern + `|` + commentPattern + `\\n`

// substitutionUnitPattern matches what shellUnitPattern matches bar a closing parenthesis.
// A run of it so ends with the command substitution it stands in.
const substitutionUnitPattern = "([[:space:];&|(>`]" + `|\\[^"\\]|` + unbrokenUnitPattern + `)`

// quotedSubstitutionOpenPattern matches a double-quoted string from its opening through the $( of a substitution in it.
// It matches no string that holds a < before the substitution,
// so the body of a heredoc inside the string is never read as commands.
const quotedSubstitutionOpenPattern = `\\"([^"\\<]|\\([^"\\]|\\([^"\\]|\\.)))*[$]\(`

// shellLineUnitPattern matches what shellUnitPattern matches except an unescaped newline.
// A run of it thus stays on one line.
// It reads a comment as unquoted text.
const shellLineUnitPattern = `([^"\\'<]|\\[^"\\n]|'[^']*'|` + doubleQuotedOpenPattern + `\\"|` + escapedCharacterPattern + `|<[^<"\\'(])`

// lineSeparatorPattern matches what ends one command and puts the next word on the line in command position:
// a ; & | ( <( >( or backtick, which also covers $( and ( subshells.
const lineSeparatorPattern = `[;&|` + "`" + `]|[<>]?\(`

// caseArmPattern matches the opening of a case arm: the in or the ;; before it, then its patterns and their parenthesis.
// An arm with a quote, a parenthesis or an escaped character in its patterns is no match.
// An arm with a comment before it is none either.
const caseArmPattern = `([[:space:]]in([[:space:]]|\\[nt])|;;&?|;&)([[:space:]]|\\[nt])*\(?[^()"\\;&<>#'` + "`" + `]+\)`

// reachPattern returns a pattern matching a run of units up to a command position, or nothing.
// The position is right after a separator or a case arm's opening, or after a newline, which a comment may precede.
// A separator after a heredoc operator counts only on that operator's line, which lineUnit reads.
func reachPattern(unit, lineUnit, comment string) string {
	return `(` + unit + `*(` + lineSeparatorPattern + `|` + caseArmPattern + `|(` + comment + `)?\\n|<<-?` + lineUnit + `*(` + lineSeparatorPattern + `)))?`
}

// commandStartPattern matches the payload from the start of the command through any closed heredocs, bodies included.
// What follows it reads on from the command's start or from the line after a heredoc's closing line.
var commandStartPattern = sync.OnceValue(func() string {
	return commandFieldPattern + `(` + shellUnitPattern + `*` + closedHeredocPattern() + `)*`
})

// whitespaceRunPattern matches a run of whitespace that no JSON escape stands in.
const whitespaceRunPattern = `[[:space:]]+`

// wordGapPattern matches what parts two words of a command: spaces, JSON-escaped tabs and continued lines.
const wordGapPattern = `([[:space:]]|\\t|\\\\\\n)+`

// simpleSubstitutionPattern matches a command substitution that holds no quote, backslash or parenthesis.
const simpleSubstitutionPattern = `[$]\([^()"\\']*\)`

// shellDashCPattern matches a shell given its script as an argument and the whitespace before the script:
// sh, bash, dash, ksh or zsh, any flag words, and then -c alone or ending a cluster such as -lc or -ec.
const shellDashCPattern = `(ba|da|k|z)?sh([[:space:]]+-[A-Za-z-]+)*[[:space:]]+-[A-Za-z]*c[A-Za-z]*[[:space:]]+`

// singleQuotedScriptStringOpenPattern matches the opening of a double-quoted string in a single-quoted shell -c script.
// It matches the opening JSON-escaped double quote and the characters inside the string so far.
// A single quote closes the script, even inside that string.
const singleQuotedScriptStringOpenPattern = `\\"([^"\\']|\\([^"\\]|\\([^"\\']|\\.)))*`

// singleQuotedScriptEscapePattern matches a shell backslash and the character after it in a single-quoted script.
const singleQuotedScriptEscapePattern = `\\\\([^"\\']|\\.)`

// singleQuotedScriptCommentPattern matches a comment in a single-quoted script up to its line's end.
const singleQuotedScriptCommentPattern = `#([^"\\']|\\[^n])*`

// singleQuotedScriptUnitPattern matches one unit of a single-quoted shell -c script as JSON encodes it:
// what shellUnitPattern matches bar a single-quoted string.
// A single quote closes the script, even inside a double-quoted string or a comment of the script.
const singleQuotedScriptUnitPattern = `(` + wordBreakUnitPattern + `|(` + wordCharacterPattern + `|` + singleQuotedScriptStringOpenPattern + `\\"|` +
	singleQuotedScriptEscapePattern + `)#*|` + lessThanUnitPattern + `|` + singleQuotedScriptCommentPattern + `\\n)`

// singleQuotedScriptLineUnitPattern matches what singleQuotedScriptUnitPattern matches except an unescaped newline.
// A run of it thus stays on one line.
const singleQuotedScriptLineUnitPattern = `([^"\\'<]|\\[^"\\n]|` + singleQuotedScriptStringOpenPattern + `\\"|` + singleQuotedScriptEscapePattern + `|<[^<"\\'(])`

// doubleQuotedScriptEscapePattern matches a shell backslash and the character after it in a double-quoted script.
// The outer shell reads the script first, so a backslash of the script is two in the command.
const doubleQuotedScriptEscapePattern = `\\\\([^"\\]|\\([^"\\]|\\([^"\\]|\\([^"\\]|\\([^"\\]|\\["\\])))))`

// doubleQuotedScriptCommentPattern matches a comment in a double-quoted script up to its line's end.
const doubleQuotedScriptCommentPattern = `#([^"\\]|\\[^n"\\]|\\\\(\\["\\])?)*`

// doubleQuotedScriptQuotedPattern matches a quoted string in a double-quoted script, as an alternation body.
// Escaped double quotes delimit a double-quoted one.
const doubleQuotedScriptQuotedPattern = `'[^'"]*'|` + rmDoubleQuotedScriptStringOpenPattern + `\\\\\\"`

// doubleQuotedScriptUnitPattern matches one unit of a double-quoted shell -c script as JSON encodes it:
// what shellUnitPattern matches, with the script's own double quotes escaped.
// An unescaped double quote closes the script, even inside a single-quoted string of the script.
const doubleQuotedScriptUnitPattern = `(` + wordBreakUnitPattern + `|(` + wordCharacterPattern + `|` + doubleQuotedScriptQuotedPattern + `|` +
	doubleQuotedScriptEscapePattern + `)#*|` + lessThanUnitPattern + `|` + doubleQuotedScriptCommentPattern + `\\n)`

// doubleQuotedScriptLineUnitPattern matches what doubleQuotedScriptUnitPattern matches except an unescaped newline.
// A run of it thus stays on one line.
const doubleQuotedScriptLineUnitPattern = `([^"\\'<]|\\[^"\\n]|` + doubleQuotedScriptQuotedPattern + `|` + doubleQuotedScriptEscapePattern + `|<[^<"\\'(])`

// shellScope is one place a command can stand in the payload JSON.
// The places are the top level, a single-quoted shell -c script and a double-quoted one.
// It carries the place's own reading of a command's words.
type shellScope struct {
	// quoted matches one quoted string a word of the scope can hold, as an alternation body.
	quoted string
	// quotedOpen matches the opening of such a string and the characters inside it so far.
	quotedOpen string
	// escaped matches a shell backslash and the character after it, bar a newline.
	escaped string
	// closing is the character a bare word of the scope excludes besides the shell's own.
	// It is the quote that closes a single-quoted script.
	closing string
	// escapeExcluded is the characters a JSON escape pair in the scope's text may not hold after its backslash.
	// It is in bracket syntax.
	escapeExcluded string
	// rm is how the computed-path rm scan reads quoting in the scope.
	rm rmReading
}

// The places a command can stand.
var (
	topLevelScope = shellScope{
		quoted:         `'[^']*'|` + doubleQuotedOpenPattern + `\\"`,
		quotedOpen:     `('[^']*|` + doubleQuotedOpenPattern + `)`,
		escaped:        `\\\\([^"\\]|\\[^n])`,
		escapeExcluded: "n",
		rm:             rmTopLevelReading,
	}
	singleQuotedScriptScope = shellScope{
		quoted:         singleQuotedScriptStringOpenPattern + `\\"`,
		quotedOpen:     singleQuotedScriptStringOpenPattern,
		escaped:        `\\\\([^"\\']|\\[^n])`,
		closing:        "'",
		escapeExcluded: "n",
		rm:             rmSingleQuotedScriptReading,
	}
	doubleQuotedScriptScope = shellScope{
		quoted:         `'[^'"]*'`,
		quotedOpen:     `'[^'"]*`,
		escaped:        `\\\\[^"\\]`,
		escapeExcluded: `n"`,
		rm:             rmDoubleQuotedScriptReading,
	}
)

// argument returns a grep -E pattern matching one argument word of a command in the scope as JSON encodes it:
// unquoted characters, escaped characters and quoted strings run together.
// A separator, a parenthesis, a redirect operator, a backtick or a line's end ends the word.
func (scope shellScope) argument() string {
	return `([^[:space:]"\\;&|()'<>` + "`" + `]|` + scope.quoted + `|` + scope.escaped + `)+`
}

// word returns a grep -E pattern matching the characters of one command-line word in the scope.
func (scope shellScope) word() string {
	return `[^[:space:]"\\;&|()` + scope.closing + "`" + `]*`
}

// goWordEnd returns a grep -E pattern matching what ends a word in the scope.
// It is a separator, whitespace, a quote the scope reads as a word end, or the end of the payload.
func (scope shellScope) goWordEnd() string {
	return `([[:space:]"\\;&|()` + scope.closing + "`" + `]|$)`
}

// goArguments returns a grep -E pattern matching the rest of a command line in the scope after a go subcommand.
// It ends on whitespace and takes anything up to the next separator, JSON-escaped newline or the end of the scope.
func (scope shellScope) goArguments() string {
	return `(([^;&|\\` + scope.closing + `]|\\[^` + scope.escapeExcluded + `])*[[:space:]])?`
}

// pathPrefixPattern matches the directories before a program's name in a command word, or nothing.
const pathPrefixPattern = "([^[:space:]\"\\\\;&|()`]*/)?"

// commandWordPrefix returns a grep -E pattern matching what may stand between command position and the command word.
// It is any run of these words, then a path prefix:
// a shell keyword that opens a command, such as do and then, with ! and {;
// an assignment;
// env, exec, nohup, sudo, time, timeout or xargs, optionally path-prefixed;
// a flag, with its value where one of env, time, timeout and xargs takes the value as a word of its own;
// and a duration, as timeout takes one.
// The order of the words is not checked, since no other order is a command the shell runs.
// The flags of all wrappers are read alike.
// So sudo -E echo git push is falsely denied: the echo is read as the value of -E, which takes none in sudo.
// value matches the characters of an assigned value or a flag's value, or nothing.
func commandWordPrefix(value string) string {
	return `(` + wordGapPattern + `)?((do|then|else|if|elif|while|until|!|\{|` +
		pathPrefixPattern + `(env|exec|nohup|sudo|time|timeout|xargs)|[0-9.]+[smhd]?|` +
		`([A-Za-z_][A-Za-z0-9_]*[+]?=|-|(-[0-9A-Za-z]*[CEILPadfknosu]|--(chdir|unset|argv0|signal|kill-after|max-args|max-procs|max-chars|arg-file|delimiter|process-slot-var|format|output))` + wordGapPattern + `)` + value +
		`)` + wordGapPattern + `)*` + pathPrefixPattern
}

// scriptValuePattern matches the value of an assignment or a flag before a command word in a shell -c script.
// A quoted value is no match there.
const scriptValuePattern = "[^[:space:]\"\\\\;&|()'<>`]*"

// The prefixes of a command word at the top level and in a shell -c script.
var (
	topLevelPrefixPattern = sync.OnceValue(func() string {
		return commandWordPrefix(`(` + topLevelScope.argument() + `|` + simpleSubstitutionPattern + `)*`)
	})
	scriptPrefixPattern = sync.OnceValue(func() string { return commandWordPrefix(scriptValuePattern) })
)

// quotedSubstitutionReachPattern matches a run of units up to a command position in a substitution in a quoted string.
// The string is double-quoted, and the position is the substitution's start or right after a separator in it.
const quotedSubstitutionReachPattern = shellUnitPattern + `*` + quotedSubstitutionOpenPattern +
	`(` + substitutionUnitPattern + `*(` + lineSeparatorPattern + `|\\n))?`

// topLevelPositionPattern matches the payload up to a command word at the top level, a path prefix included.
// A command word of a substitution in a double-quoted string counts.
var topLevelPositionPattern = sync.OnceValue(func() string {
	return commandStartPattern() + `(` + reachPattern(shellUnitPattern, shellLineUnitPattern, commentPattern) +
		`|` + quotedSubstitutionReachPattern + `)` + topLevelPrefixPattern()
})

// The reaches from a shell -c script's opening quote, itself included, up to a command word in the script.
var (
	singleQuotedScriptReachPattern = sync.OnceValue(func() string {
		return `'` + reachPattern(singleQuotedScriptUnitPattern, singleQuotedScriptLineUnitPattern, singleQuotedScriptCommentPattern) + scriptPrefixPattern()
	})
	doubleQuotedScriptReachPattern = sync.OnceValue(func() string {
		return `\\"` + reachPattern(doubleQuotedScriptUnitPattern, doubleQuotedScriptLineUnitPattern, doubleQuotedScriptCommentPattern) + scriptPrefixPattern()
	})
)

// SharedPatterns returns the long texts that most rows' patterns hold word for word, none of them inside another.
// An engine whose launch bounds the size of its hooks can pass each one once.
func SharedPatterns() []string {
	return []string{topLevelPositionPattern(), singleQuotedScriptReachPattern(), doubleQuotedScriptReachPattern()}
}

// commandPositionPattern returns the grep -E prefix that puts the pattern after it in command position.
// A path prefix is optional.
// It matches the raw PreToolUse payload JSON.
// Command position is the start of the command, or right after a separator or a case arm's opening.
// The start of the line after a closed heredoc is one too.
// The start of a $( substitution in a double-quoted string, and right after a separator in it, count at the top level.
// The places outside such a string count inside the script of a shell -c in command position too, one level deep.
// The words commandWordPrefix names may precede the command word.
// It sees static text only.
// It misreads an escaped quote inside a $'...' string.
// It also misreads a quote inside a command substitution that itself stands in a double-quoted string.
// It sees nothing after the operator's line of a heredoc that closedHeredocPattern does not match.
// Inside a script it sees nothing after the line of any heredoc operator.
// A substitution inside a double-quoted string passes when it is spelled with backticks or a < stands before it there.
// It passes in a shell -c script too, and so does a command after a parenthesis closed inside the substitution.
// A command in a case arm passes when the arm's patterns hold a quote, a parenthesis or an escaped character.
// It passes too when a comment stands before the arm.
// A command after a < before a quote or a backslash, as in <"f" or <<<"f", passes.
// So does one behind a wrapper the prefix does not list, or behind a timeout whose duration is a variable.
// So does one behind an assignment of an unquoted substitution holding a quote or a parenthesis.
// X=$(basename "$PWD") git push is such a command.
// So does one behind a quoted duration or a quoted assignment given to env, as in timeout "60" git push.
// For a delimiter word outside heredocDelimiterWords, a line holding a bare word alone may close the body.
// A later body line that opens with a refused spelling is then falsely denied.
// A tab-indented line holding the listed word of a << operator is taken for its closing line,
// so an unpaired quote later in the body hides the commands after the heredoc.
// In a script, one behind an assignment of a quoted value passes too.
// A script behind a nested shell -c, eval or find -exec hides its commands,
// and a lone single quote inside a double-quoted script hides the commands after it.
var commandPositionPattern = sync.OnceValue(func() string {
	return topLevelPositionPattern() + `(` + shellDashCPattern + `(` + singleQuotedScriptReachPattern() + `|` + doubleQuotedScriptReachPattern() + `))?`
})

// commandRowPattern returns the grep -E pattern of a command word in command position in any scope.
// What build returns for a scope follows the command position there.
// build returns a pattern that is grouped on its own when it holds a top-level alternation.
// Each whitespaceRunPattern in that pattern also matches a continued line between two words.
func commandRowPattern(build func(scope shellScope) string) string {
	row := func(scope shellScope) string {
		return strings.ReplaceAll(build(scope), whitespaceRunPattern, wordGapPattern)
	}
	return topLevelPositionPattern() + `(` + strings.Join([]string{
		row(topLevelScope),
		shellDashCPattern + `(` + singleQuotedScriptReachPattern() + row(singleQuotedScriptScope) + `|` + doubleQuotedScriptReachPattern() + row(doubleQuotedScriptScope) + `)`,
	}, "|") + `)`
}

// lazyCommandRowPattern returns a function that returns the command row pattern of build.
// The pattern is built once, at the function's first call, and calls at the same time are safe.
func lazyCommandRowPattern(build func(scope shellScope) string) func() string {
	return sync.OnceValue(func() string { return commandRowPattern(build) })
}
