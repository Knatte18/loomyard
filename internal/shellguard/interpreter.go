// interpreter.go holds the shell-edit deny's pattern for an interpreter script that writes files.
// The script is given inline or by heredoc.

package shellguard

import "sync"

// scriptInterpreterPattern matches the command word of an interpreter that can run a script given in the command:
// python, python3 or python3.<minor>, perl, ruby, node, nodejs or php.
const scriptInterpreterPattern = `(python(3(\.[0-9]+)?)?|perl|ruby|nodejs|node|php)`

// inlineScriptFlagPattern matches a flag that hands an interpreter its script on the command line:
// a short flag ending in c, e, r, p or E, alone or ending a cluster such as -ne, or --eval or --print.
// The flag is followed by whitespace, an = or a quote.
// Any argument word of that shape counts, such as node -r, perl -c or python -E, which take no script.
// A write call spelled later in the command after such a word is thus falsely denied, a script-file run included.
const inlineScriptFlagPattern = `(-[A-Za-z0-9]*[cerpE]|--(eval|print))([[:space:]=']|\\")`

// commandStringRestPattern matches the rest of the command string as JSON encodes it, every later line included.
const commandStringRestPattern = `([^"\\]|\\.)*`

// fileWriteCallPattern matches a call that writes a file in a Python, Perl, Ruby, Node or PHP script as JSON encodes it.
// It is a write method such as .write(, write_text or writeFileSync, an append or write stream, or an in-place fileinput.
// It is also an open whose arguments hold, before the closing parenthesis or a semicolon, a > or a quoted write mode.
// A mode after nested parentheses one level deep is matched, and one behind a deeper nesting passes.
// A write mode is w, a or x, with any b, t or +, or r with a + and any b or t.
// Its quote may be single, double or a shell-escaped double quote.
const fileWriteCallPattern = `(\.write(lines)?[[:space:]]*\(|write_(text|bytes)|write(Text)?File|appendFile|createWriteStream|fwrite|file_put_contents|inplace[[:space:]]*=` +
	`|open([[:space:]]*\(|[[:space:]]+)([^;)"\\]|\\[^n]|\(([^;()"\\]|\\[^n])*\))*` +
	`(>|(\\\\\\"|\\"|')([wax][bt+]*|r[bt]*\+[bt]*)(\\\\\\"|\\"|')))`

// interpreterWritePattern matches an interpreter in command position given its script in the command.
// The rest of the command string must hold a file write call.
// The script comes through an inline script flag or a heredoc or here-string on the interpreter's own command.
// At the top level it may also come through a heredoc whose operator line pipes into the interpreter.
var interpreterWritePattern = sync.OnceValue(func() string {
	ownScript := commandRowPattern(func(scope shellScope) string {
		arguments := `([[:space:]]+` + scope.argument() + `)*`
		return scriptInterpreterPattern + `(` + arguments + `[[:space:]]+` + inlineScriptFlagPattern + `|` + arguments + `[[:space:]]*<<)` +
			commandStringRestPattern + fileWriteCallPattern
	})
	return ownScript + `|(` + commandStartPattern() + shellUnitPattern + `*<<-?` + shellLineUnitPattern + `*\|` + topLevelPrefixPattern() +
		scriptInterpreterPattern + `[^A-Za-z0-9_./-]` + commandStringRestPattern + fileWriteCallPattern + `)`
})
