// referencerule.go implements ReferenceRule, which finds in a command a reference to fabric's two-checkout mechanism.

package fabricengine

import (
	"regexp"
	"strings"

	"github.com/Knatte18/loomyard/internal/weftname"
)

// spellingPattern matches a fabric-driving command spelling (lym fabric/weft/warp) in command position.
// Command position is the start of the command or follows a shell separator,
// and the spelling may sit behind command wrappers, env assignments and a directory prefix.
// It runs over the command with quoted spans blanked, so `grep "lym fabric remove" doc.md` is text.
// A spelling hidden inside a quoted `bash -c "…"` is not caught; the rule guards against a slip, not an adversary.
var spellingPattern = regexp.MustCompile(
	"(?:^|[;&|(\\n`]|\\$\\()\\s*(?:(?:env|exec|command|nohup|time|xargs)\\s+|\\w+=\\S*\\s+)*" +
		`(?:\S*[/\\])?lym(?:\.exe)?\s+(?:fabric|weft|warp)\b`,
)

// gateSegmentPattern matches a `lym gate` invocation in command position.
// The segment runs up to the next separator over a quote-blanked copy.
// The ampersand of a redirect (`2>&1`, `>&2`, `&>`) stays inside the segment,
// so an argument after it is still a gate argument.
var gateSegmentPattern = regexp.MustCompile(
	"(?:^|[;&|(\\n`]|\\$\\()\\s*(?:(?:env|exec|command|nohup|time|xargs)\\s+|\\w+=\\S*\\s+)*" +
		"(?:\\S*[/\\\\])?lym(?:\\.exe)?\\s+gate\\b(?:[0-9]*[<>]&[0-9-]*|&>|[^;&|()\\n`])*",
)

// heredocOpener matches a heredoc redirection (`<<EOF`, `<<-EOF`, `<<'EOF'`, `<<"EOF"`) and captures its delimiter word.
var heredocOpener = regexp.MustCompile(`<<-?\s*['"]?(\w+)['"]?`)

// ReferenceRule finds in a command a reference to fabric's two-checkout mechanism.
// It knows the command spelling and the sibling-name shape, but not any one worktree's own sibling path,
// so a plan can be checked with it before any worktree exists.
// Heredoc bodies are dropped before any match, since a file an agent writes is content, not a command it runs.
// A weft sibling counts as a path when the name follows a path separator, quoted or not.
// A bare word ending in the weft suffix counts only outside quotes and outside a `lym gate` invocation.
// A gate argument such as a card ID may end in the suffix.
// Construct via NewReferenceRule; the zero value is not valid.
type ReferenceRule struct {
	pathPattern *regexp.Regexp
	barePattern *regexp.Regexp
}

// referenceTrim holds the separators a match may end on, trimmed from the returned text.
const referenceTrim = " \t\r\n/\\\"'`;&|)"

// NewReferenceRule returns the location-free reference rule.
// It compiles its regexes once, so repeated calls never recompile them.
func NewReferenceRule() *ReferenceRule {
	weftSuffix := regexp.QuoteMeta(weftname.Suffix)
	// The suffix must end the name: `\b` alone would match inside a slug such as `fabric-readd-weft-push`.
	nameEnd := "(?:$|[\\s/\\\\\"'`;&|)])"
	// A path segment never holds a shell or regex metacharacter,
	// so a backslash escape in a quoted search pattern (`grep "a\|-weft"`) is not read as a Windows separator.
	segment := "[^\\s/\\\\\"'`|&;()<>*?\\[\\]{}$]*"
	return &ReferenceRule{
		pathPattern: regexp.MustCompile("[/\\\\]" + segment + weftSuffix + nameEnd),
		barePattern: regexp.MustCompile(`\S*` + weftSuffix + nameEnd),
	}
}

// MatchPath reports the sibling-name reference in cmd, if any.
// A separator-prefixed name is found with quotes intact;
// a bare word is searched on a copy with quoted spans and `lym gate` invocations blanked.
// The returned text has no trailing separator.
func (r *ReferenceRule) MatchPath(cmd string) (string, bool) {
	cmd = stripHeredocBodies(cmd)
	if m := r.pathPattern.FindString(cmd); m != "" {
		return strings.TrimRight(m, referenceTrim), true
	}
	bareView := gateSegmentPattern.ReplaceAllStringFunc(blankQuoted(cmd), func(segment string) string {
		return strings.Repeat(" ", len(segment))
	})
	if m := r.barePattern.FindString(bareView); m != "" {
		return strings.TrimRight(m, referenceTrim), true
	}
	return "", false
}

// MatchSpelling reports the fabric-driving command spelling in cmd, if any.
// The search runs on a copy with heredoc bodies stripped and quoted spans blanked.
func (r *ReferenceRule) MatchSpelling(cmd string) (string, bool) {
	m := spellingPattern.FindString(blankQuoted(stripHeredocBodies(cmd)))
	if m == "" {
		return "", false
	}
	return strings.TrimSpace(strings.TrimLeft(m, ";&|(\n`$")), true
}

// stripHeredocBodies returns cmd with the body of every heredoc removed.
// Leading tabs on the delimiter line are allowed, as `<<-` permits.
// An unterminated heredoc drops everything after its opener line.
func stripHeredocBodies(cmd string) string {
	lines := strings.Split(cmd, "\n")
	kept := make([]string, 0, len(lines))
	var pending []string
	for _, line := range lines {
		if len(pending) > 0 {
			if strings.TrimLeft(line, "\t") == pending[0] {
				pending = pending[1:]
			}
			continue
		}
		kept = append(kept, line)
		for _, m := range heredocOpener.FindAllStringSubmatch(line, -1) {
			pending = append(pending, m[1])
		}
	}
	return strings.Join(kept, "\n")
}

// blankQuoted returns cmd with every single- and double-quoted span replaced by spaces, quotes included.
// A backslash outside single quotes escapes the next character, as in POSIX shells;
// an unterminated quote blanks to the end of the command.
func blankQuoted(cmd string) string {
	var b strings.Builder
	b.Grow(len(cmd))
	var quote rune
	escaped := false
	for _, r := range cmd {
		keep := false
		switch {
		case escaped:
			escaped = false
			keep = quote == 0
		case r == '\\' && quote != '\'':
			escaped = true
			keep = quote == 0
		case quote == 0 && (r == '\'' || r == '"'):
			quote = r
		case r == quote:
			quote = 0
		default:
			keep = quote == 0
		}
		if keep {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()
}
