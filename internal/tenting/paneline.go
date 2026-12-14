// paneline.go renders the pane line that runs a shell line inside tenter.
// It reads such a line back to the line it runs.

package tenting

import (
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/shell"
)

// Line returns the line, in sh's dialect, that runs line through a POSIX shell inside c.
// A non-empty ConfigDir is set for tenter alone, as a command-scoped assignment.
// The zero Confinement returns line unchanged.
func (c Confinement) Line(sh shell.Shell, line string) string {
	return c.LineWithEnv(sh, line, nil)
}

// LineWithEnv returns the line, in sh's dialect, that runs line through a POSIX shell inside c.
// The variable each NAME=value entry of env names is set for that shell.
// tenter passes on only the variables its policy keeps, so they are set inside the confinement, through env.
// The returned line holds each name alone, so a log of it shows no value:
// the value is the one the outer shell holds, which the caller sets in that shell's environment.
// A name the shell cannot expand is left out.
// A Session start also sets InsideEnv inside the confinement, and a non-empty TempDir sets TMPDIR there.
// c's Env is applied there with its values, each removal ahead of every assignment.
// A non-empty PathPrefix sets PATH there to that directory followed by the outer shell's PATH.
// A non-empty ConfigDir is set for tenter alone.
// The zero Confinement returns line unchanged.
func (c Confinement) LineWithEnv(sh shell.Shell, line string, env []string) string {
	if c.Tenter == "" {
		return line
	}
	words := []string{sh.Invoke(c.Tenter), Program, "run"}
	for _, name := range slices.Sorted(maps.Keys(c.Values)) {
		words = append(words, setFlag, sh.Quote(name+"="+c.Values[name]))
	}
	words = append(words, "--")
	if len(env) > 0 || c.Session || c.TempDir != "" || len(c.Env) > 0 || c.PathPrefix != "" {
		words = append(words, sh.Quote(envProgram))
		names := slices.Sorted(maps.Keys(c.Env))
		// env reads its options before its assignments, so every removal comes first.
		for _, name := range names {
			if c.Env[name] == "" {
				words = append(words, sh.Quote(unsetFlag), sh.Quote(name))
			}
		}
		if c.Session {
			words = append(words, sh.Quote(InsideEnv+"="+insideValue))
		}
		if c.TempDir != "" {
			words = append(words, sh.Quote(tempDirEnv+"="+c.TempDir))
		}
		for _, name := range names {
			if c.Env[name] != "" {
				words = append(words, sh.Quote(name+"="+c.Env[name]))
			}
		}
		if c.PathPrefix != "" {
			words = append(words, sh.Quote("PATH="+c.PathPrefix)+outerPathTail)
		}
		for _, entry := range env {
			// The name is checked before it goes into the line unquoted.
			if name, _, _ := strings.Cut(entry, "="); shellName.MatchString(name) {
				words = append(words, name+`="$`+name+`"`)
			}
		}
	}
	words = append(words, sh.Quote(innerShell), innerFlag, sh.Quote(line))
	wrapped := strings.Join(words, " ")
	if c.ConfigDir == "" {
		return wrapped
	}
	return sh.WithEnv(ConfigDirEnv, c.ConfigDir, wrapped)
}

// outerPathTail ends a PATH word with the PATH of the shell that runs the line, which that shell expands.
const outerPathTail = `:"$PATH"`

// Unwrap answers the line that line, a POSIX pane line, runs inside tenter, followed by what line runs after tenter.
// It also reports whether line opens with a tenter start.
// It reads the start in the shape Line writes in the POSIX dialect.
// It also reads that shape without the Program verb, as a line stored when tenter was a program of its own holds it.
// Any binary path, config directory and placeholders are read past.
// So are the quoted variables set or removed inside the confinement, a PATH that ends in the shell's own included.
// A line that does not open with either shape comes back unchanged, with false.
// The answer starts no tenter: a caller that must keep it confined wraps it again.
func Unwrap(line string) (string, bool) {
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
	posix := shell.Posix()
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
