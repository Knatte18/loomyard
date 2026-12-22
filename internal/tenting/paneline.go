// paneline.go reads a stored pane line that starts a program inside tenter back to the line it runs.

package tenting

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/shell"
)

// The words of a stored tenter start, besides the binary's path and the values it carries.
const (
	// setFlag is `tenter run`'s flag that gives a placeholder its value for one start.
	setFlag = "--set"
	// envProgram is the program that sets the started program's environment inside the tent.
	envProgram = "env"
	// innerShell is the POSIX shell that runs the shell line inside the tent, and innerFlag its flag.
	innerShell = "sh"
	innerFlag  = "-c"
)

// outerPathTail ends a PATH word of a stored line with the PATH of the shell that runs the line.
const outerPathTail = `:"$PATH"`

// Unwrap answers the line that line, a POSIX pane line, runs inside its wrap, followed by what line runs after the wrap.
// It also reports whether line opens with a wrap, which is a tenter start.
// The start may lack the Program verb, as a line stored when tenter was a program of its own does.
// Any binary path, config directory and placeholders are read past.
// So are the quoted variables set or removed inside the tent.
// A stored line may hold a PATH among them that ends in the outer shell's own, which is read past too.
// A line that opens with no such start comes back unchanged, with false.
// The answer starts no tenter.
func Unwrap(line string) (string, bool) {
	posix := shell.Posix()
	rest, ok := cutTenterStart(line)
	shellWords := posix.Quote(innerShell) + " " + innerFlag + " "
	if after, found := strings.CutPrefix(rest, posix.Quote(envProgram)+" "); ok && found {
		rest = after
		for ok && !strings.HasPrefix(rest, shellWords) {
			rest, ok = skipQuoted(rest, "")
			if ok {
				rest, ok = strings.CutPrefix(strings.TrimPrefix(rest, outerPathTail), " ")
			}
		}
	}
	if ok {
		rest, ok = strings.CutPrefix(rest, shellWords)
	}
	if !ok {
		return line, false
	}
	inner, tail, ok := cutQuoted(rest)
	if !ok {
		return line, false
	}
	return inner + tail, true
}

// cutTenterStart drops a tenter start from the front of line, up to and including the `--` that ends its options.
// It reports whether line opens with one.
func cutTenterStart(line string) (string, bool) {
	rest, ok := line, true
	if after, found := strings.CutPrefix(rest, ConfigDirEnv+"="); found {
		rest, ok = skipQuoted(after, " ")
	}
	if ok {
		rest, ok = skipQuoted(rest, "")
	}
	if ok {
		rest = strings.TrimPrefix(rest, " "+Program)
		rest, ok = strings.CutPrefix(rest, " run")
	}
	setWord := " " + setFlag + " "
	for ok && strings.HasPrefix(rest, setWord) {
		rest, ok = skipQuoted(strings.TrimPrefix(rest, setWord), "")
	}
	if ok {
		rest, ok = strings.CutPrefix(rest, " -- ")
	}
	return rest, ok
}

// skipQuoted drops one POSIX-quoted word from the front of s, then next, and reports whether both were there.
func skipQuoted(s, next string) (string, bool) {
	_, rest, ok := cutQuoted(s)
	if !ok {
		return s, false
	}
	return strings.CutPrefix(rest, next)
}

// cutQuoted reads one word from the front of s in the form a POSIX quote writes:
// single-quoted runs, joined by backslash-escaped quotes.
// It answers the word's value, the rest of s, and whether s opened with such a word.
func cutQuoted(s string) (string, string, bool) {
	var word strings.Builder
	read := false
	for {
		switch {
		case strings.HasPrefix(s, `\'`):
			word.WriteByte('\'')
			s = s[2:]
		case strings.HasPrefix(s, "'"):
			end := strings.IndexByte(s[1:], '\'')
			if end < 0 {
				return "", "", false
			}
			word.WriteString(s[1 : 1+end])
			s = s[2+end:]
		default:
			return word.String(), s, read
		}
		read = true
	}
}
