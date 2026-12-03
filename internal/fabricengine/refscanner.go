// refscanner.go implements RefScanner, which reports whether a command references fabric's two-checkout mechanism.

package fabricengine

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// spellingPattern matches a fabric-driving command spelling (lym fabric/weft/warp) in command position.
// Command position is the start of the command or follows a shell separator,
// and the spelling may sit behind command wrappers, env assignments and a directory prefix.
// It runs over the command with quoted spans blanked, so `grep "lym fabric remove" doc.md` is text.
// A spelling hidden inside a quoted `bash -c "…"` is not caught; the audit guards against a slip, not an adversary.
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

// ReferenceRule is the location-free part of the fabric-reference audit.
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

// RefScanner detects a command that references fabric's two-checkout mechanism.
// It reports a fabric-driving command spelling in command position, a path touching a weft sibling worktree,
// and the worktree's own sibling path when it is spelled out exactly.
// Construct via NewRefScanner; the zero value is not valid.
type RefScanner struct {
	rule         *ReferenceRule
	exactPattern *regexp.Regexp
}

// NewRefScanner returns a RefScanner for l's worktree.
// It compiles its regexes once, so repeated calls never recompile them.
func NewRefScanner(l *lymcwd.Location) *RefScanner {
	return &RefScanner{
		rule:         NewReferenceRule(),
		exactPattern: regexp.MustCompile(regexp.QuoteMeta(RecordsWorktree(l))),
	}
}

// Matches reports whether cmd references fabric's two-checkout mechanism.
func (s *RefScanner) Matches(cmd string) bool {
	if s.exactPattern.MatchString(stripHeredocBodies(cmd)) {
		return true
	}
	if _, ok := s.rule.MatchPath(cmd); ok {
		return true
	}
	_, ok := s.rule.MatchSpelling(cmd)
	return ok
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
	return blankQuotedSpans(cmd, false)
}

// blankQuotedSpans returns cmd with quoted spans replaced by spaces, quotes included.
// With singleOnly set, it blanks single-quoted spans only and keeps double-quoted ones.
// A shell runs a substitution inside double quotes but never inside single quotes.
func blankQuotedSpans(cmd string, singleOnly bool) string {
	var b strings.Builder
	b.Grow(len(cmd))
	var quote rune
	escaped := false
	for _, r := range cmd {
		before := quote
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
		if singleOnly && (before == '"' || quote == '"') {
			keep = true
		}
		if keep {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// readOnlyCommands is the closed list of readers a read-only command is built from.
var readOnlyCommands = map[string]bool{
	"cat": true, "head": true, "tail": true, "ls": true, "wc": true, "grep": true, "jq": true, "cut": true,
}

// substitutionMarkers are the spellings of command and process substitution.
var substitutionMarkers = []string{"$(", "`", "<(", ">("}

// IsReadOnlyCommand reports whether cmd is built only from allow-listed read forms, each in command position.
// The forms may be joined by `|`, `||`, `;`, `&&` or a newline.
// The allowed forms are:
// the readers cat, head, tail, ls, wc, grep, jq and cut;
// `lym` help and the `lym fabric` readers;
// a closed set of `git` reads optionally behind `-C <dir>`;
// a quiet `sed` print script.
// Any output redirection, command or process substitution, backgrounding, parameter or arithmetic expansion,
// and any other command or form reports false.
// The stderr redirections `2>&1` and `2>/dev/null` are dropped before the redirection scan.
// Quoted spans are text; a substitution is found with only single-quoted spans blanked.
// A shell runs a substitution inside double quotes.
// A first word with a quote or a backslash is never read-only, since it is not a name the list can match.
// A command that declares its own `--json`, local or persistent on a group, shadows the global flag and runs.
// The classifier does not know that set of commands, so a test over the real command tree pins it.
// The classifier assumes bash or zsh with any glob option set, and it sees static shape only.
func IsReadOnlyCommand(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return false
	}
	substitutionView := blankQuotedSpans(cmd, true)
	for _, marker := range substitutionMarkers {
		if strings.Contains(substitutionView, marker) {
			return false
		}
	}
	cmd = dropStderrRedirections(cmd)
	unquoted := blankQuoted(cmd)
	if strings.Contains(unquoted, ">") {
		return false
	}
	// Each replacement keeps its length, so the separated copy stays rune-aligned with cmd.
	separated := strings.NewReplacer("&&", " ;", "||", " ;", "\n", ";", "|", ";").Replace(unquoted)
	if strings.Contains(separated, "&") {
		return false
	}
	original, hidden := []rune(cmd), []rune(separated)
	segmentStart := 0
	for i := 0; i <= len(hidden); i++ {
		if i < len(hidden) && hidden[i] != ';' {
			continue
		}
		if !readOnlySegment(string(original[segmentStart:i])) {
			return false
		}
		segmentStart = i + 1
	}
	return true
}

// stderrRedirections are the two redirections of standard error that write nothing a reader could change.
var stderrRedirections = []string{"2>&1", "2>/dev/null"}

// dropStderrRedirections blanks each whitespace-delimited unquoted token equal to one of stderrRedirections.
// A token that opens its segment is the exception.
// The blanks keep cmd's length in runes, so the result stays aligned with a quote-blanked copy of itself.
func dropStderrRedirections(cmd string) string {
	original, view := []rune(cmd), []rune(blankQuoted(cmd))
	for i := 0; i < len(view); {
		if unicode.IsSpace(view[i]) {
			i++
			continue
		}
		start := i
		for i < len(view) && !unicode.IsSpace(view[i]) {
			i++
		}
		// A real space must border the token, since a blanked quote also reads as a space in view.
		bordered := (start == 0 || unicode.IsSpace(original[start-1])) && (i == len(original) || unicode.IsSpace(original[i]))
		if bordered && slices.Contains(stderrRedirections, string(view[start:i])) && !opensSegment(view, start) {
			for j := start; j < i; j++ {
				original[j] = ' '
			}
		}
	}
	return string(original)
}

// opensSegment reports whether only blanks separate view[at] from the start of the command or a segment separator.
func opensSegment(view []rune, at int) bool {
	for j := at - 1; j >= 0; j-- {
		switch {
		case strings.ContainsRune(";&|\n", view[j]):
			return true
		case !unicode.IsSpace(view[j]):
			return false
		}
	}
	return true
}

// readOnlySegment reports whether one separated segment, judged in its raw text, is read-only.
func readOnlySegment(segment string) bool {
	fields := strings.Fields(segment)
	if len(fields) == 0 {
		return false
	}
	if readOnlyCommands[fields[0]] {
		return readOnlyReaderSegment(segment)
	}
	if fields[0] != "lym" && fields[0] != "git" && fields[0] != "sed" {
		return false
	}
	words, ok := splitShellWords(segment)
	if !ok {
		return false
	}
	switch fields[0] {
	case "lym":
		return readOnlyLymSegment(words)
	case "git":
		return readOnlyGitSegment(words)
	}
	return readOnlySedSegment(words)
}

// readOnlyReaderSegment reports whether a listed reader's segment has no unquoted parenthesis or dollar expansion.
// A zsh glob qualifier runs code through a parenthesis, and a parameter expansion through a `$`;
// the substitution markers catch neither.
// A `$` followed by whitespace, a double quote or the segment's end passes.
// A regex anchor such as `a$` is therefore read-only, and the ANSI-C quote `$'…'` is not.
func readOnlyReaderSegment(segment string) bool {
	if strings.ContainsAny(blankQuoted(segment), "()") {
		return false
	}
	view, raw := []rune(blankQuotedSpans(segment, true)), []rune(segment)
	for i, r := range view {
		if r != '$' || i+1 == len(raw) {
			continue
		}
		if follower := raw[i+1]; !unicode.IsSpace(follower) && follower != '"' {
			return false
		}
	}
	return true
}

// shellWord is one word of a segment after the shell's quote removal.
type shellWord struct {
	// text is the word with its quotes removed.
	text string
	// quoted is whether any part of the word was quoted.
	quoted bool
	// glob is whether an unquoted `*`, `?`, `[` or `#`, or a leading `^`, makes the word a zsh glob.
	glob bool
}

// splitShellWords splits one segment into shellWords, honouring single and double quotes.
// It reports false when any word holds `$` or a backslash, quoted or not, or an unquoted brace or parenthesis.
// It also reports false for an unterminated quote, since the shell would expand or reinterpret the word.
func splitShellWords(segment string) ([]shellWord, bool) {
	var words []shellWord
	var current strings.Builder
	var word shellWord
	var quote rune
	inWord := false
	for _, r := range segment {
		if r == '$' || r == '\\' {
			return nil, false
		}
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				current.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord, word.quoted = r, true, true
		case unicode.IsSpace(r):
			if inWord {
				word.text = current.String()
				words = append(words, word)
				current.Reset()
				word, inWord = shellWord{}, false
			}
		case strings.ContainsRune("{}()", r):
			return nil, false
		default:
			if strings.ContainsRune("*?[#", r) || (r == '^' && !inWord) {
				word.glob = true
			}
			inWord = true
			current.WriteRune(r)
		}
	}
	if quote != 0 {
		return nil, false
	}
	if inWord {
		word.text = current.String()
		words = append(words, word)
	}
	return words, true
}

// holdsGlobCharacter reports whether text holds a glob character, wherever it came from.
func holdsGlobCharacter(text string) bool {
	return strings.ContainsAny(text, "*?[#") || strings.HasPrefix(text, "^")
}

// lymCommandWord matches a cobra verb name: lowercase letters with inner hyphens.
var lymCommandWord = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)

// isLymCommandWord reports whether word is an unquoted cobra verb name.
func isLymCommandWord(word shellWord) bool {
	return !word.quoted && lymCommandWord.MatchString(word.text)
}

// readOnlyLymSegment reports whether words, the words of one `lym` segment, are a help form or a `lym fabric` reader.
// A help form is command words then `--help` or `-h` last, or `--json` last, since the global `--json` raises help.
// A fabric reader is one of FabricReaderVerbs: `diff` takes exactly one word not starting with `-`, the rest take none.
// A word holding a glob character, quoted or not, rejects the segment.
func readOnlyLymSegment(words []shellWord) bool {
	if slices.ContainsFunc(words, func(word shellWord) bool { return holdsGlobCharacter(word.text) }) {
		return false
	}
	rest := words[1:]
	trailingJSON := len(rest) > 0 && rest[len(rest)-1].text == "--json"
	if trailingJSON {
		rest = rest[:len(rest)-1]
	}
	allCommandWords := func(candidates []shellWord) bool {
		return !slices.ContainsFunc(candidates, func(word shellWord) bool { return !isLymCommandWord(word) })
	}
	if len(rest) > 0 {
		last := rest[len(rest)-1].text
		if last == "--help" || last == "-h" {
			return allCommandWords(rest[:len(rest)-1])
		}
	}
	if trailingJSON {
		return allCommandWords(rest)
	}
	if len(rest) < 2 || !isLymCommandWord(rest[0]) || rest[0].text != "fabric" || !isLymCommandWord(rest[1]) || !slices.Contains(fabriclayout.FabricReaderVerbs(), rest[1].text) {
		return false
	}
	args := rest[2:]
	if rest[1].text == "diff" {
		return len(args) == 1 && !strings.HasPrefix(args[0].text, "-")
	}
	return len(args) == 0
}

// sedPrintScript matches one or more print commands joined by `;`.
// An address is a line number or a non-empty regex `/RE/` holding no `/`, `;` or newline, with no flag after it.
// No command but `p` is in the grammar, so a match can only read.
var sedPrintScript = regexp.MustCompile(`^(?:(?:[0-9]+|/[^/;\n]+/)(?:,(?:[0-9]+|/[^/;\n]+/))?p)(?:;(?:[0-9]+|/[^/;\n]+/)(?:,(?:[0-9]+|/[^/;\n]+/))?p)*$`)

// sedQuietFlags are the spellings of sed's quiet flag.
var sedQuietFlags = []string{"-n", "--quiet", "--silent"}

// readOnlySedSegment reports whether the words of one `sed` segment are a quiet flag, a print script, then file words.
// A file word may not start with `-` or hold an unquoted glob character, so no flag can follow the script.
func readOnlySedSegment(words []shellWord) bool {
	if len(words) < 3 || !slices.Contains(sedQuietFlags, words[1].text) || !sedPrintScript.MatchString(words[2].text) {
		return false
	}
	return !slices.ContainsFunc(words[3:], func(word shellWord) bool { return strings.HasPrefix(word.text, "-") || word.glob })
}

// gitForm is the shape of one read-only git subcommand's words after the subcommand.
type gitForm struct {
	// flags are the words starting with `-` the form admits before a `--`, matched exactly.
	flags map[string]bool
	// digitsFlag is a flag whose next word is its all-digit value, `-n`.
	digitsFlag    string
	anyDigitsFlag bool
	// flagPrefixes admit a word starting with one of them, `--format=`.
	flagPrefixes []string
	// globAfterDoubleDash admits an unquoted glob character in a word after `--`, which the form reads as a pathspec.
	globAfterDoubleDash bool
}

func gitFlagSet(words ...string) map[string]bool {
	set := make(map[string]bool, len(words))
	for _, word := range words {
		set[word] = true
	}
	return set
}

// historyForm is the shape shared by `git log` and `git show`.
var historyForm = gitForm{
	flags:         gitFlagSet("--oneline", "--stat", "--name-only", "--name-status", "--graph", "--decorate", "--all", "-s", "--no-patch"),
	digitsFlag:    "-n",
	anyDigitsFlag: true,
	flagPrefixes:  []string{"--format=", "--pretty="},

	globAfterDoubleDash: true,
}

// gitForms are the read-only git subcommands that take flags and then free positionals.
var gitForms = map[string]gitForm{
	"ls-remote": {flags: gitFlagSet("--heads", "--tags", "--refs", "-h", "-t")},
	"rev-parse": {flags: gitFlagSet("--abbrev-ref", "--short", "--verify", "-q", "--show-toplevel", "--git-dir")},
	"log":       historyForm,
	"show":      historyForm,
	"diff":      {flags: gitFlagSet("--stat", "--name-only", "--name-status", "--cached", "--staged", "--no-color"), globAfterDoubleDash: true},
	"status":    {flags: gitFlagSet("-s", "--short", "--porcelain", "-b", "--branch"), globAfterDoubleDash: true},
}

// admits reports whether args, the words after a subcommand, are made only of flags the form lists and positionals.
// A word with an unquoted glob character is rejected before the `--`, and after it unless the form admits one there.
func (f gitForm) admits(args []shellWord) bool {
	for i := 0; i < len(args); i++ {
		word := args[i]
		text := word.text
		switch {
		case text == "--":
			return f.globAfterDoubleDash || !slices.ContainsFunc(args[i+1:], func(w shellWord) bool { return w.glob })
		case word.glob:
			return false
		case !strings.HasPrefix(text, "-"):
		case f.flags[text]:
		case text == f.digitsFlag && f.digitsFlag != "":
			i++
			if i >= len(args) || !allDigits(args[i].text) {
				return false
			}
		case f.anyDigitsFlag && allDigits(text[1:]):
		case slices.ContainsFunc(f.flagPrefixes, func(prefix string) bool { return strings.HasPrefix(text, prefix) }):
		default:
			return false
		}
	}
	return true
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// readOnlyGitSegment reports whether words, the words of one `git` segment, are a listed read form.
// The only global option admitted is `-C <dir>`, both words unquoted and the directory free of a glob character.
// An unquoted glob character is rejected in a word the form does not judge.
// The shell would expand it into names that could spell a flag.
func readOnlyGitSegment(words []shellWord) bool {
	rest := words[1:]
	if len(rest) >= 2 && rest[0].text == "-C" && !rest[0].quoted {
		dir := rest[1]
		if dir.quoted || dir.glob || strings.HasPrefix(dir.text, "-") {
			return false
		}
		rest = rest[2:]
	}
	if len(rest) == 0 || rest[0].quoted {
		return false
	}
	subcommand, args := rest[0].text, rest[1:]
	if form, ok := gitForms[subcommand]; ok {
		return form.admits(args)
	}
	switch subcommand {
	case "remote":
		return readOnlyGitRemote(args)
	case "branch":
		return readOnlyGitBranch(args)
	case "cat-file":
		return len(args) == 2 && slices.Contains([]string{"-t", "-s", "-e", "-p"}, args[0].text) && !args[0].glob &&
			!strings.HasPrefix(args[1].text, "-") && !args[1].glob
	case "config":
		return len(args) >= 2 && len(args) <= 3 && slices.Contains([]string{"--get", "--get-regexp"}, args[0].text) && !args[0].glob &&
			!slices.ContainsFunc(args[1:], func(word shellWord) bool { return strings.HasPrefix(word.text, "-") || word.glob })
	}
	return false
}

// readOnlyGitRemote reports whether args, the words after `git remote`, are a read form.
func readOnlyGitRemote(args []shellWord) bool {
	if len(args) == 1 && args[0].text == "-v" {
		return true
	}
	if len(args) == 0 || args[0].quoted {
		return false
	}
	switch args[0].text {
	case "get-url":
		return gitForm{flags: gitFlagSet("--push", "--all")}.admits(args[1:]) && countPositionals(args[1:]) == 1
	case "show":
		return gitForm{flags: gitFlagSet("-n")}.admits(args[1:])
	}
	return false
}

// readOnlyGitBranch reports whether args, the words after `git branch`, are a read form.
// A `--list` pattern may hold a quoted glob character, which is text, but not an unquoted one.
func readOnlyGitBranch(args []shellWord) bool {
	if len(args) > 0 && args[0].text == "--list" {
		return !args[0].quoted && !slices.ContainsFunc(args[1:], func(word shellWord) bool { return strings.HasPrefix(word.text, "-") || word.glob })
	}
	listing := gitFlagSet("-a", "--all", "-r", "--remotes", "-v", "-vv", "--show-current")
	return !slices.ContainsFunc(args, func(word shellWord) bool { return !listing[word.text] })
}

func countPositionals(words []shellWord) int {
	count := 0
	for _, word := range words {
		if !strings.HasPrefix(word.text, "-") {
			count++
		}
	}
	return count
}
