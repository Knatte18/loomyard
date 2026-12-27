// shortfault.go words a log record as one short line for a person.
// The line says what is wrong, in which hub, and the one command that fixes it.

package logger

import (
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// Longest parts of a short line, in characters.
const (
	maxShortMessage = 160
	maxShortCause   = 120
	maxShortSubject = 60
)

// hubKey is the log field that names a record's hub by its directory.
const hubKey = "hub"

// wayForwardKey is the log field that holds a record's way forward.
const wayForwardKey = "way_forward"

// causeKeys are the log fields that say why, in order of preference.
var causeKeys = []string{"error", "err", "cause", "warning", "note", "reason"}

// subjectKeys are the log fields that say what a record is about, in the order a line names them.
var subjectKeys = []string{"slug", "worktree", "beam", "run", "action", "tier", "key", "keys", "entries", "stencils"}

var (
	// componentPattern matches the names of the code parts that open a message, such as "sheddriver: drive: ".
	componentPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*(?: [a-z0-9-]+){0,2}: (?:[a-z][a-z0-9-]*: )*`)
	// wayForwardPattern matches the words that open a way forward.
	wayForwardPattern = regexp.MustCompile(`(?i)way forward: *`)
	// quotedCommandPattern matches a quoted command and the place it is run from, when the text names one.
	quotedCommandPattern = regexp.MustCompile("[\"`](lym [^\"`]+)[\"`]" + commandPlace)
	// toldCommandPattern matches a quoted command that the text tells the reader to run.
	toldCommandPattern = regexp.MustCompile("(?i)\\b(?:run|rerun|re-run|with) [\"`](lym [^\"`]+)[\"`]" + commandPlace)
	// absolutePathPattern matches an absolute path and the character before it.
	absolutePathPattern = regexp.MustCompile(`(^|[\s"'(=])((?:/|[A-Za-z]:[\\/])[^\s"'();,:]+)`)
	// pathInHubPattern splits an absolute path into the hub directory it runs through and the path inside that hub.
	pathInHubPattern = regexp.MustCompile(`^(.*?[^\\/]` + regexp.QuoteMeta(fabriclayout.HubSuffix) + `)(?:[\\/]+(.*))?$`)
)

// commandPlace matches the place a command is run from.
const commandPlace = `( (?:from|in) (?:the|this|that) (?:hub's )?(?:prime worktree|prime|worktree))?`

// pathEnd matches what follows a path that does not go on into a longer one.
const pathEnd = "($|[\\s:;,()\"'`])"

// thisWorktree closes a fix whose command is run in the worktree the fault was found in.
const thisWorktree = "in this worktree"

// commandLeadIns are the words that may stand before the command that is a way forward's first step.
var commandLeadIns = []string{
	"", "run", "rerun", "re-run", "fix it with", "set it with", "remove it with",
	"set it in the hub's default layer with",
}

// shortFault is one fault worded for a person, without the hub it was found in.
// Two records of the same fault in different hubs give equal values.
type shortFault struct {
	level   slog.Level
	message string
	// subject names what the fault is about, empty when the record does not say.
	subject string
	// cause is why, empty when the record does not say.
	cause string
	// fix is the step that mends the fault, empty when the record names none.
	fix string
}

// faultOf returns the fault that a record of level, message and attrs reports.
func faultOf(level slog.Level, message string, attrs []slog.Attr) shortFault {
	cause := ""
	for _, key := range causeKeys {
		if cause = attrText(attrs, key); cause != "" {
			break
		}
	}
	wayForward := attrText(attrs, wayForwardKey)
	if wayForward != "" {
		wayForward = "way forward: " + wayForward
	}
	hubDir, worktree := hubPathsOf(attrs)
	fix := fixIn(withoutHub(wayForward, hubDir), withoutHub(message, hubDir), withoutHub(cause, hubDir))
	if before, here := strings.CutSuffix(fix, thisWorktree); here && worktree != "" {
		fix = before + "in the worktree " + worktree
	}
	cause = joinAfterColon(beforeWayForward(withoutHub(cause, hubDir)))
	var subjects []string
	for _, key := range subjectKeys {
		if value := attrText(attrs, key); value != "" {
			subjects = append(subjects, key+" "+shorten(baseNames(value), maxShortSubject))
		}
	}
	return shortFault{
		level:   level,
		message: plainMessage(message),
		subject: strings.Join(subjects, ", "),
		cause:   shorten(baseNames(firstClause(cause)), maxShortCause),
		fix:     fix,
	}
}

// hubPathsOf returns the directory of the hub that attrs name, by the hub field or by a path inside a hub,
// and the name of the first worktree of a hub that a path in attrs lies in.
// Each is empty when attrs name none.
func hubPathsOf(attrs []slog.Attr) (hubDir, worktree string) {
	if hub := attrText(attrs, hubKey); absolutePathPattern.MatchString(hub) {
		hubDir = strings.TrimRight(hub, `/\`)
	}
	for _, attr := range attrs {
		for _, path := range absolutePathPattern.FindAllStringSubmatch(attr.Value.Resolve().String(), -1) {
			parts := pathInHubPattern.FindStringSubmatch(path[2])
			if parts == nil {
				continue
			}
			if hubDir == "" {
				hubDir = parts[1]
			}
			if inside := strings.FieldsFunc(parts[2], isPathBreak); worktree == "" && len(inside) > 0 {
				worktree = inside[0]
			}
		}
	}
	return hubDir, worktree
}

// withoutHub returns text with the directory of the hub at hubDir worded as "the hub",
// and the directory of its prime worktree as "the prime worktree".
// A longer path inside the hub is left as it is, and so is all of text when hubDir is empty.
func withoutHub(text, hubDir string) string {
	if hubDir == "" {
		return text
	}
	name := strings.TrimSuffix(filepath.Base(hubDir), fabriclayout.HubSuffix)
	prime := regexp.MustCompile(regexp.QuoteMeta(hubDir) + `[\\/]` + regexp.QuoteMeta(name) + pathEnd)
	text = prime.ReplaceAllString(text, "the prime worktree${1}")
	hub := regexp.MustCompile(`(?:the hub )?` + regexp.QuoteMeta(hubDir) + pathEnd)
	return hub.ReplaceAllString(text, "the hub${1}")
}

// line returns the fault as one line that names hubs.
func (f shortFault) line(hubs []string) string {
	line := "warning: "
	if f.level >= slog.LevelError {
		line = "error: "
	}
	line += f.message
	var where []string
	switch len(hubs) {
	case 0:
	case 1:
		where = append(where, "hub "+hubs[0])
	default:
		last := len(hubs) - 1
		where = append(where, "hubs "+strings.Join(hubs[:last], ", ")+" and "+hubs[last])
	}
	if f.subject != "" {
		where = append(where, f.subject)
	}
	if len(where) > 0 {
		line += " (" + strings.Join(where, "; ") + ")"
	}
	if f.cause != "" {
		line += ": " + f.cause
	}
	if f.fix == "" {
		return line + "; -v prints the whole text"
	}
	fix := f.fix
	if len(hubs) > 1 {
		fix = strings.ReplaceAll(fix, "from the hub's prime", "from each hub's prime")
	}
	return line + "; fix: " + fix
}

// hubOf returns the name of the hub that attrs name, by the hub field or by a path inside a hub.
// It is empty when they name none.
func hubOf(attrs []slog.Attr) string {
	if hub := attrText(attrs, hubKey); hub != "" {
		return strings.TrimSuffix(filepath.Base(hub), fabriclayout.HubSuffix)
	}
	for _, attr := range attrs {
		for _, part := range strings.FieldsFunc(attr.Value.Resolve().String(), isPathBreak) {
			if name, isHub := strings.CutSuffix(part, fabriclayout.HubSuffix); isHub && name != "" {
				return name
			}
		}
	}
	return ""
}

// isPathBreak reports whether r ends a path element in running text.
func isPathBreak(r rune) bool {
	return strings.ContainsRune("/\\ \t\n\"'`:;,()", r)
}

// attrText returns the trimmed text of the attribute key of attrs, empty when attrs hold none.
func attrText(attrs []slog.Attr, key string) string {
	at := slices.IndexFunc(attrs, func(attr slog.Attr) bool { return attr.Key == key })
	if at < 0 {
		return ""
	}
	return strings.TrimSpace(attrs[at].Value.Resolve().String())
}

// plainMessage returns message without the code parts that open it and without its way forward.
func plainMessage(message string) string {
	message = beforeWayForward(componentPattern.ReplaceAllString(message, ""))
	if told := toldCommandPattern.FindStringIndex(message); told != nil {
		before := message[:told[0]]
		if at := max(strings.LastIndex(before, "; "), strings.LastIndex(before, " -- ")); at > 0 {
			message = before[:at]
		}
	}
	return shorten(strings.ReplaceAll(message, " (non-fatal)", ""), maxShortMessage)
}

// beforeWayForward returns text up to its way forward.
func beforeWayForward(text string) string {
	if at := wayForwardPattern.FindStringIndex(text); at != nil {
		text = text[:at[0]]
	}
	return strings.TrimRight(text, " \t\n;,.:-")
}

// joinAfterColon returns text with its first line break replaced by a space when the first line ends in a colon.
// Such a line only announces what the next one says.
func joinAfterColon(text string) string {
	first, rest, found := strings.Cut(text, "\n")
	first = strings.TrimRight(first, " \t\r")
	if !found || !strings.HasSuffix(first, ":") {
		return text
	}
	return first + " " + strings.TrimLeft(rest, " \t")
}

// firstClause returns text up to its first semicolon or line break.
func firstClause(text string) string {
	if at := strings.IndexAny(text, ";\n"); at >= 0 {
		text = text[:at]
	}
	return strings.TrimSpace(text)
}

// fixIn returns the step that the first of texts to name one tells the reader to take.
// A command goes before a way forward that does not open with one, and the result is empty when no text names either.
func fixIn(texts ...string) string {
	steps := ""
	for _, text := range texts {
		command := ""
		if at := wayForwardPattern.FindStringIndex(text); at != nil {
			text = text[at[1]:]
			command = openingCommand(text)
			if steps == "" {
				steps = shorten(baseNames(firstClause(text)), maxShortCause)
			}
		} else {
			command = onlyToldCommand(text)
		}
		if command != "" {
			return command
		}
	}
	return steps
}

// openingCommand returns the step that runs the command a way forward opens with, empty when its first step is another.
func openingCommand(wayForward string) string {
	at := quotedCommandPattern.FindStringSubmatchIndex(wayForward)
	if at == nil || !slices.Contains(commandLeadIns, strings.ToLower(strings.TrimSpace(wayForward[:at[0]]))) {
		return ""
	}
	command := quotedCommandPattern.FindStringSubmatch(wayForward)
	return "run `" + command[1] + "`" + command[2]
}

// onlyToldCommand returns the step that runs the one command text tells the reader to run.
// It is empty when text names none, or two or more different ones.
func onlyToldCommand(text string) string {
	told := toldCommandPattern.FindAllStringSubmatch(text, -1)
	if len(told) == 0 || slices.ContainsFunc(told, func(command []string) bool { return command[1] != told[0][1] }) {
		return ""
	}
	return "run `" + told[0][1] + "`" + told[0][2]
}

// baseNames returns text with each absolute path in it cut to its last element.
func baseNames(text string) string {
	return absolutePathPattern.ReplaceAllStringFunc(text, func(match string) string {
		parts := absolutePathPattern.FindStringSubmatch(match)
		path := strings.TrimRight(parts[2], `/\`)
		return parts[1] + path[strings.LastIndexAny(path, `/\`)+1:]
	})
}

// shorten returns text on one line, cut at a word and closed with an ellipsis when it is longer than limit characters.
func shorten(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	cut := string(runes[:limit])
	if at := strings.LastIndex(cut, " "); at > 0 {
		cut = cut[:at]
	}
	return cut + "…"
}
