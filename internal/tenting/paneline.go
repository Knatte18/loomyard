// paneline.go renders the pane line that runs a shell line inside tenter, or with the git shim and no tenter.
// It reads either line back to the line it runs.

package tenting

import (
	"maps"
	"os"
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
// So is a name c's TentNames holds: the entries are set after c's Env, so one of them would replace c's value.
// A Session start also sets InsideEnv inside the confinement.
// c's Env is applied there with its values, each removal ahead of every assignment.
// A non-empty PathPrefix sets PATH there to that directory followed by another PATH.
// That other PATH is OuterPath, or the outer shell's PATH when OuterPath is empty.
// A non-empty ConfigDir is set for tenter alone.
// A non-empty Label labels the start.
// A PaneStrand start's label takes the strand name the line's shell holds in place of its run.
// A hub name of half of tenter's label limit or more is the exception.
// The zero Confinement returns line unchanged.
func (c Confinement) LineWithEnv(sh shell.Shell, line string, env []string) string {
	if c.Tenter == "" {
		return line
	}
	words := []string{sh.Invoke(c.Tenter), Program, "run"}
	for _, name := range slices.Sorted(maps.Keys(c.Values)) {
		words = append(words, setFlag, sh.Quote(name+"="+c.Values[name]))
	}
	words = append(words, c.labelWords(sh)...)
	words = append(words, "--")
	if len(env) > 0 || c.Session || len(c.Env) > 0 || c.PathPrefix != "" {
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
		for _, name := range names {
			if c.Env[name] != "" {
				words = append(words, sh.Quote(name+"="+c.Env[name]))
			}
		}
		switch {
		case c.PathPrefix == "":
		case c.OuterPath == "":
			words = append(words, sh.Quote("PATH="+c.PathPrefix)+outerPathTail)
		default:
			words = append(words, sh.Quote("PATH="+c.PathPrefix+string(os.PathListSeparator)+c.OuterPath))
		}
		for _, entry := range env {
			// The name is checked before it goes into the line unquoted.
			if name, _, _ := strings.Cut(entry, "="); shellName.MatchString(name) && !slices.Contains(c.TentNames, name) {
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

// ShimLine returns the line, in sh's dialect, that runs line through a POSIX shell outside every tent.
// That shell gets env's variables, set in name order with their values.
// Its PATH is shimDir followed by the PATH of the shell that runs the returned line.
// It is the pane line of a session that finds lym's git shim first on its PATH and runs under no confinement.
func ShimLine(sh shell.Shell, env map[string]string, shimDir, line string) string {
	words := []string{sh.Quote(envProgram)}
	for _, name := range slices.Sorted(maps.Keys(env)) {
		words = append(words, sh.Quote(name+"="+env[name]))
	}
	words = append(words, sh.Quote("PATH="+shimDir)+outerPathTail, sh.Quote(innerShell), innerFlag, sh.Quote(line))
	return strings.Join(words, " ")
}

// Unwrap answers the line that line, a POSIX pane line, runs inside its wrap, followed by what line runs after the wrap.
// It also reports whether line opens with a wrap: a tenter start, or the shape ShimLine writes.
// It reads the start in the shape Line writes in the POSIX dialect.
// It also reads that shape without the Program verb, as a line stored when tenter was a program of its own holds it.
// Any binary path, config directory, placeholders and label are read past.
// So are the quoted variables set or removed inside the confinement, a PATH that ends in the shell's own included.
// A ShimLine shape's quoted variables are read past the same way.
// A line that opens with none of these shapes comes back unchanged, with false.
// The answer starts no tenter and puts no shim on PATH: a caller that must keep either wraps it again.
func Unwrap(line string) (string, bool) {
	posix := shell.Posix()
	envWord := posix.Quote(envProgram) + " "
	rest, ok := line, true
	// A ShimLine shape opens with the env program, where a tenter start opens with tenter's binary.
	if !strings.HasPrefix(line, envWord) {
		rest, ok = cutTenterStart(line)
	}
	shellWords := posix.Quote(innerShell) + " " + innerFlag + " "
	if after, found := strings.CutPrefix(rest, envWord); ok && found {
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
		rest, ok = cutLabel(rest)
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
