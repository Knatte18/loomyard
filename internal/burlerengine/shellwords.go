// shellwords.go reads a fork's Bash command as the fork audit sees it.
// It splits the command into segments of words and expands the shell variables the command itself sets.
// It also resolves a shell path lexically.

package burlerengine

import (
	"path"
	"slices"
	"strings"
)

// shellWord is one word of a shell segment, with its quotes removed.
type shellWord struct {
	// text is the word with its quotes and escapes removed.
	text string
	// expansions holds each $ of text the shell expands: one outside single quotes and not escaped.
	expansions []shellExpansion
	// plainPrefix is the byte length of the leading run of text written with no quote or escape.
	plainPrefix int
}

// shellExpansion is one $ of a word that the shell expands.
type shellExpansion struct {
	// at is the byte offset of the $ in the word's text.
	at int
	// quoted reports whether the $ stood inside double quotes, so the shell neither splits nor globs its value.
	quoted bool
}

// shellSegment is the words of a command between two control operators.
type shellSegment struct {
	words []shellWord
	// persists reports whether the shell surely runs an assignment in this segment and keeps it for later segments.
	// It is false after a &&, a ||, a pipe or a &, and before a pipe.
	// It is false throughout a && or || list that a & backgrounds, and inside parentheses or backquotes.
	// It stays false from the first compound command, here-document or new field separator of the command on.
	persists bool
}

// shellCompoundOpeners holds the words that open a command whose body the shell may skip, repeat or confine.
var shellCompoundOpeners = []string{"for", "while", "until", "if", "case", "select", "function", "{"}

// shellCommandPrefixes holds the words that may stand before the name of the command a segment runs.
var shellCommandPrefixes = []string{"!", "time", "if", "then", "elif", "else", "while", "until", "do", "{", "builtin", "command"}

// shellCodeRunners holds the command names that may run the text they read as shell code.
var shellCodeRunners = []string{
	"sh", "bash", "dash", "zsh", "ksh", "mksh", "ash", "csh", "tcsh", "fish", "busybox",
	"su", "ssh", "parallel", "eval", "source", ".",
}

// shellCommandWrappers holds the command names that run one of their arguments as a command.
var shellCommandWrappers = []string{"sudo", "doas", "env", "exec", "nohup", "nice", "setsid", "stdbuf", "timeout", "xargs"}

// hereDocument is a here-document that a line of a command opens; its body follows the line.
type hereDocument struct {
	// delimiter is the word that ends the body, with its quotes removed.
	delimiter string
	// quoted reports whether the delimiter was quoted or escaped, so the shell expands nothing in the body.
	quoted bool
	// stripsTabs reports whether <<- opened it, so the shell ignores the leading tabs of each body line.
	stripsTabs bool
}

// shellVariables maps each shell variable a command has set so far to its expanded value.
type shellVariables map[string]string

// splittingWords holds the words of a segment whose unexpanded text the shell may split into several words.
type splittingWords map[string]bool

// includes reports whether the shell may split word into several words.
func (words splittingWords) includes(word string) bool {
	return words[word]
}

// apply follows the effect of segment on variables and returns its words, each known variable expanded.
// splitting holds those of the words that the shell may split further, at a value the audit did not expand.
// A segment made only of NAME=value words sets each variable in turn, its value expanded first.
// It forgets the variable instead when the value holds a command substitution, since that value is unknown.
// It also forgets it when the shell may skip the segment or run it in a subshell.
// Any other segment forgets every variable a word of it may set.
// Such a word holds the name alone, before =, += or [, or attached to -v.
// A loop, a read, an export or a $(...) split into several words may set it in a way the audit does not follow.
// A segment that runs eval or a sourced file, or that sets a new field separator, forgets every variable.
// A variable the command never set stays as written, a $ word that matches no created repository.
// A word written with no quote that expands to nothing is left out, as the shell leaves it out.
func (variables shellVariables) apply(segment shellSegment) (words []string, splitting splittingWords) {
	assigns := isAssignmentSegment(segment.words)
	words = make([]string, 0, len(segment.words))
	splitting = splittingWords{}
	for _, word := range segment.words {
		expanded, substitutes, splits := variables.expand(word)
		if expanded == "" && len(word.expansions) > 0 && word.plainPrefix == len(word.text) {
			continue
		}
		words = append(words, expanded)
		if splits {
			splitting[expanded] = true
		}
		if !assigns {
			continue
		}
		name, value, _ := strings.Cut(expanded, "=")
		if substitutes || !segment.persists {
			delete(variables, name)
		} else {
			variables[name] = value
		}
	}
	for _, word := range segment.words {
		// A ( or a backquote glued to a word opens a subshell, so each piece after one may name a variable too.
		pieces := strings.FieldsFunc(word.text, func(r rune) bool { return r == '(' || r == '`' })
		// The first piece of an assignment word is the assignment followed above.
		if assigns && len(pieces) > 0 {
			pieces = pieces[1:]
		}
		for _, piece := range pieces {
			delete(variables, shellNameSetBy(piece))
		}
	}
	if runsUnseenShellCode(words) || setsFieldSeparator(segment.words) {
		clear(variables)
	}
	return words, splitting
}

// setsFieldSeparator reports whether words give IFS a non-empty value, so the shell may split later values elsewhere.
func setsFieldSeparator(words []shellWord) bool {
	return slices.ContainsFunc(words, func(word shellWord) bool {
		value, found := strings.CutPrefix(word.text, "IFS=")
		return found && value != ""
	})
}

// climbedAnchoredPath reports whether dir marks an anchored path in which a .. climbs above the leading ~ or $ word.
// It returns that path without the ../ the mark adds.
func climbedAnchoredPath(dir string) (anchored string, climbs bool) {
	anchored, climbs = strings.CutPrefix(dir, "../")
	if !climbs || !isAnchoredShellPath(anchored) || cleanShellPath(anchored) != dir {
		return "", false
	}
	return anchored, true
}

// shellNameSetBy returns the variable a command may set through word, "" when there is none.
// That is the word's leading name when it stands alone, stands before =, += or [, or is attached to -v.
func shellNameSetBy(word string) string {
	word = strings.TrimPrefix(word, "-v")
	end := 0
	for end < len(word) && isShellNameByte(word[end], end == 0) {
		end++
	}
	rest := word[end:]
	if rest == "" || strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, "+=") || strings.HasPrefix(rest, "[") {
		return word[:end]
	}
	return ""
}

// runsUnseenShellCode reports whether words run eval or a sourced file, whose assignments the audit cannot see.
func runsUnseenShellCode(words []string) bool {
	for len(words) > 0 && (slices.Contains(shellCommandPrefixes, words[0]) || isPrefixAssignment(words[0])) {
		words = words[1:]
	}
	return len(words) > 0 && (words[0] == "eval" || words[0] == "source" || words[0] == ".")
}

// isPrefixAssignment reports whether word sets a variable when it stands before a command name.
func isPrefixAssignment(word string) bool {
	name, _, assigns := strings.Cut(word, "=")
	return assigns && isShellName(strings.TrimSuffix(name, "+"))
}

// expand returns word with each expandable $NAME and ${NAME} of a known variable replaced by its value.
// A reference outside double quotes stays as written when its value holds whitespace or a glob character.
// The shell would not keep such a value as one word.
// It also reports whether word holds a command substitution, a $( or a backquote.
// splits reports whether the shell may split expanded at text left unexpanded:
// an unquoted $ or value holding one, a list such as "$@" or "${a[@]}", or any backquote.
func (variables shellVariables) expand(word shellWord) (expanded string, substitutes, splits bool) {
	var builder strings.Builder
	last := 0
	for _, expansion := range word.expansions {
		at := expansion.at
		builder.WriteString(word.text[last:at])
		rest := word.text[at+1:]
		name, length := shellVariableReference(rest)
		value, known := variables[name]
		switch {
		case strings.HasPrefix(rest, "("):
			substitutes = true
			splits = splits || !expansion.quoted
			builder.WriteByte('$')
			last = at + 1
		case known && (expansion.quoted || !strings.ContainsAny(value, " \t\n*?[")):
			splits = splits || !expansion.quoted && isUnexpandedShellWord(value)
			builder.WriteString(value)
			last = at + 1 + length
		default:
			splits = splits || !expansion.quoted || isShellListReference(rest)
			builder.WriteByte('$')
			last = at + 1
		}
	}
	builder.WriteString(word.text[last:])
	backquoted := strings.ContainsRune(word.text, '`')
	return builder.String(), substitutes || backquoted, splits || backquoted
}

// isShellListReference reports whether the text after a $ opens with a reference to a list.
// The shell keeps a list as several words even inside double quotes.
func isShellListReference(rest string) bool {
	if strings.HasPrefix(rest, "{") {
		body, _, _ := strings.Cut(rest, "}")
		return strings.Contains(body, "@")
	}
	return strings.HasPrefix(rest, "@")
}

// shellVariableReference returns the variable name that rest, the text after a $, opens with, and the bytes it spans.
// It reads NAME and {NAME}; any other form, such as ${NAME:-x} or $1, yields "" and 0.
func shellVariableReference(rest string) (name string, length int) {
	if strings.HasPrefix(rest, "{") {
		end := strings.IndexByte(rest, '}')
		if end > 1 && isShellName(rest[1:end]) {
			return rest[1:end], end + 1
		}
		return "", 0
	}
	for length < len(rest) && isShellNameByte(rest[length], length == 0) {
		length++
	}
	return rest[:length], length
}

// isAssignmentSegment reports whether words holds only NAME=value words, so the shell sets each as a variable.
// The name and its = must be written with no quote or escape.
func isAssignmentSegment(words []shellWord) bool {
	if len(words) == 0 {
		return false
	}
	for _, word := range words {
		equals := strings.IndexByte(word.text, '=')
		if equals <= 0 || equals >= word.plainPrefix || !isShellName(word.text[:equals]) {
			return false
		}
	}
	return true
}

// opensCompoundCommand reports whether words, a segment's, open a compound command.
func opensCompoundCommand(words []shellWord) bool {
	for len(words) > 0 && (words[0].text == "!" || words[0].text == "time") {
		words = words[1:]
	}
	return len(words) > 0 && slices.Contains(shellCompoundOpeners, words[0].text)
}

// isShellName reports whether name is a valid shell variable name.
func isShellName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isShellNameByte(name[i], i == 0) {
			return false
		}
	}
	return true
}

// isShellNameByte reports whether b may stand in a shell variable name, where first marks its leading byte.
func isShellNameByte(b byte, first bool) bool {
	return b == '_' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || !first && '0' <= b && b <= '9'
}

// splitShellSegments splits cmd into segments at unquoted ;, &, &&, |, || and newlines, each segment a list of words.
// A single or double quoted run is part of one word with its quotes removed.
// An unquoted < or > redirection is no word.
// The operator, its target word, and any unquoted file-descriptor number before it are dropped;
// an & after the operator is dropped too, so 2>/dev/null is never read as an operand.
// A backslash-newline pair is removed, so a continued line stays in its segment.
// A # at the start of a word comments out the rest of its line.
// Any other backslash outside single quotes escapes the next character, so an escaped quote opens no quoted run.
// A here-document's body is data and yields no segment.
// Every body of the command splits into segments like any other line in three cases.
// First, the command may run shell code outside the bodies.
// It may when a word names a shell-code runner, bare or behind a path, or when output goes to a >( ) process.
// It may when sudo or doas starts a shell with -s or -i.
// It may when a command name, or any word behind a wrapper such as env, holds a $ or backquote the audit cannot read.
// Second, a body with an unquoted delimiter holds a $( or a backquote.
// Third, a body has no line equal to its delimiter, or has a line that opens with the delimiter and a ).
// A << inside (( )) is a shift and opens no here-document.
// Each word records which of its $ characters the shell expands, and whether each stood in double quotes.
// Each segment records whether an assignment in it holds for the segments after it.
func splitShellSegments(cmd string) []shellSegment {
	// The runner may stand on any line, so the whole command is split before the bodies' fate is known.
	if segments, allData := splitShellText(cmd, true); allData && !mayRunShellCode(segments) {
		return segments
	}
	segments, _ := splitShellText(cmd, false)
	return segments
}

// splitShellText splits cmd into segments.
// It leaves out here-document bodies when skipsBodies is set, and reads them as lines of commands otherwise.
// allData is false when it was to leave out a body that the shell may not read as data alone.
// It is also false when output goes to a >( ) process, which may read a body as commands.
func splitShellText(cmd string, skipsBodies bool) (segments []shellSegment, allData bool) {
	var words []shellWord
	var word strings.Builder
	var expansions []shellExpansion
	plainPrefix := 0
	inWord := false
	wordQuoted := false
	var quote rune
	dropNextWord := false
	// opener is the operator that opened the current segment, "" at the start of cmd.
	opener := ""
	depth := 0
	backquoted := false
	// nested reports whether the current segment opened inside parentheses or backquotes.
	nested := false
	compound := false
	// writesToProcess reports whether a >( ) process substitution takes output, whose command is dropped as a target.
	writesToProcess := false
	// listStart is the index of the first segment of the && or || list the current segment belongs to.
	listStart := 0
	// hereDocuments holds the here-documents the current line opened, in order.
	var hereDocuments []hereDocument
	// readsDelimiter reports whether the next word is a here-document's delimiter, and stripsTabs whether <<- opened it.
	readsDelimiter, stripsTabs := false, false
	// arithmetic counts the (( pairs left open, inside which << is a shift.
	arithmetic := 0
	resetWord := func() {
		word.Reset()
		expansions = nil
		plainPrefix = 0
		inWord = false
		wordQuoted = false
	}
	endWord := func() {
		if inWord {
			if readsDelimiter {
				document := hereDocument{delimiter: word.String(), quoted: wordQuoted, stripsTabs: stripsTabs}
				hereDocuments = append(hereDocuments, document)
				readsDelimiter = false
			}
			if !dropNextWord {
				words = append(words, shellWord{text: word.String(), expansions: expansions, plainPrefix: plainPrefix})
			}
			dropNextWord = false
			resetWord()
		}
	}
	// sequences reports whether operator runs the command beside it unconditionally, in the shell itself.
	sequences := func(operator string) bool {
		return operator == "" || operator == ";" || operator == "\n"
	}
	endSegment := func(closer string) {
		endWord()
		dropNextWord = false
		readsDelimiter = false
		compound = compound || opensCompoundCommand(words) || setsFieldSeparator(words)
		persists := !compound && !nested && sequences(opener) && (sequences(closer) || closer == "&&" || closer == "||")
		segments = append(segments, shellSegment{words: words, persists: persists})
		// A & backgrounds the whole list it ends, so the shell keeps nothing that list assigns.
		if closer == "&" {
			for i := listStart; i < len(segments); i++ {
				segments[i].persists = false
			}
		}
		// A line break after &&, || or | continues that operator onto the next line.
		if !(len(words) == 0 && closer == "\n" && (opener == "&&" || opener == "||" || opener == "|")) {
			opener = closer
			if sequences(closer) || closer == "&" {
				listStart = len(segments)
			}
		}
		nested = depth > 0 || backquoted
		words = nil
	}

	runes := []rune(cmd)
	// follows reports whether the rune after position i is r.
	follows := func(i int, r rune) bool {
		return i+1 < len(runes) && runes[i+1] == r
	}
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote == '"' && r == '\\' && i+1 < len(runes):
			i++
			word.WriteRune(runes[i])
		case quote != 0:
			if r == quote {
				quote = 0
				continue
			}
			if quote == '"' && r == '$' {
				expansions = append(expansions, shellExpansion{at: word.Len(), quoted: true})
			}
			word.WriteRune(r)
		case r == '\\' && follows(i, '\n'):
			i++
		case r == '#' && !inWord:
			for i+1 < len(runes) && runes[i+1] != '\n' {
				i++
			}
		case r == '\\' && i+1 < len(runes):
			i++
			word.WriteRune(runes[i])
			inWord = true
			wordQuoted = true
		case r == '\'' || r == '"':
			quote = r
			inWord = true
			wordQuoted = true
		case r == '<' || r == '>':
			if fd := word.String(); inWord && !wordQuoted && fd != "" && strings.Trim(fd, "0123456789") == "" {
				resetWord()
			}
			endWord()
			// A body may run in another shell or through eval or source,
			// so no assignment is kept from the here-document on.
			opensHereDocument := r == '<' && follows(i, '<') && !follows(i+1, '<') && arithmetic == 0
			if opensHereDocument {
				compound = true
			}
			for follows(i, '<') || follows(i, '>') {
				i++
			}
			if follows(i, '&') {
				i++
			}
			writesToProcess = writesToProcess || r == '>' && follows(i, '(')
			if opensHereDocument {
				readsDelimiter, stripsTabs = true, follows(i, '-')
				if stripsTabs {
					i++
				}
			}
			dropNextWord = true
		case r == ';' || r == '\n':
			endSegment(string(r))
			if r != '\n' {
				continue
			}
			if skipsBodies && len(hereDocuments) > 0 {
				end, data := endOfHereDocumentBodies(runes, i, hereDocuments)
				if !data {
					return nil, false
				}
				i = end
			}
			hereDocuments = nil
		case r == '&' && follows(i, '&'):
			i++
			endSegment("&&")
		case r == '|' && follows(i, '|'):
			i++
			endSegment("||")
		case r == '|' && follows(i, '&'):
			i++
			endSegment("|")
		case r == '&' && follows(i, '>'):
			// &> redirects both output streams and ends no segment.
			endWord()
		case r == '&' || r == '|':
			endSegment(string(r))
		case r == ' ' || r == '\t' || r == '\r':
			endWord()
		default:
			switch r {
			case '$':
				expansions = append(expansions, shellExpansion{at: word.Len()})
			case '(':
				depth++
				if follows(i, '(') {
					arithmetic++
				}
			case ')':
				depth--
				if follows(i, ')') && arithmetic > 0 {
					arithmetic--
				}
				// An empty pair of parentheses defines a function, whose body the shell runs only when it is called.
				before := i - 1
				for before >= 0 && (runes[before] == ' ' || runes[before] == '\t') {
					before--
				}
				// A ) that closes nothing means the nesting is lost, so no later assignment can be placed either.
				compound = compound || depth < 0 || before >= 0 && runes[before] == '('
			case '`':
				backquoted = !backquoted
			}
			word.WriteRune(r)
			inWord = true
			if !wordQuoted {
				plainPrefix = word.Len()
			}
		}
	}
	endSegment("")
	return segments, !writesToProcess
}

// mayRunShellCode reports whether a command of segments may run a here-document's body as shell code.
// It may when a word names a shell-code runner, bare or behind a directory path.
// A . counts only as a command name or before a word that is no option, so the directory in find . -name does not.
// It may also when a command name holds a $ or backquote the audit cannot read.
// Behind a wrapper such as sudo or env, every word may be the command name.
// It may also when sudo or doas has an option holding s or i, which may start a shell.
func mayRunShellCode(segments []shellSegment) bool {
	unreadable := func(word shellWord) bool { return isUnexpandedShellWord(word.text) }
	for _, segment := range segments {
		words := segment.words
		for len(words) > 0 && (strings.Trim(words[0].text, "(`") == "" ||
			slices.Contains(shellCommandPrefixes, words[0].text) || isPrefixAssignment(words[0].text)) {
			words = words[1:]
		}
		if len(words) == 0 {
			continue
		}
		names := words[:1]
		command := path.Base(strings.TrimLeft(words[0].text, "(`"))
		if slices.Contains(shellCommandWrappers, command) {
			names = words
		}
		if slices.ContainsFunc(names, unreadable) {
			return true
		}
		if (command == "sudo" || command == "doas") && slices.ContainsFunc(words[1:], mayStartShell) {
			return true
		}
		for i, word := range words {
			sources := i < len(names) || i+1 < len(words) && !strings.HasPrefix(words[i+1].text, "-")
			if namesShellCodeRunner(word) && (word.text != "." || sources) {
				return true
			}
		}
	}
	return false
}

// mayStartShell reports whether word is an option holding s or i, the letters by which sudo and doas start a shell.
func mayStartShell(word shellWord) bool {
	return strings.HasPrefix(word.text, "-") && strings.ContainsAny(word.text, "si")
}

// namesShellCodeRunner reports whether word names a shell-code runner.
// The name may be bare, behind a directory path or glued to a parenthesis or a backquote.
func namesShellCodeRunner(word shellWord) bool {
	pieces := strings.FieldsFunc(word.text, func(r rune) bool { return r == '(' || r == ')' || r == '`' })
	return slices.ContainsFunc(pieces, func(piece string) bool {
		return slices.Contains(shellCodeRunners, piece[strings.LastIndexByte(piece, '/')+1:])
	})
}

// endOfHereDocumentBodies returns the index of the last rune of the bodies of documents, read in order.
// The first body starts after the newline at start.
// Each body ends with its line equal to its delimiter, leading tabs ignored when <<- opened it.
// data is false when a body has no such line, since the delimiter may be misread.
// It is false when a line opens with the delimiter and a ), where the shell may end a body inside $( ).
// It is also false when a body with an unquoted delimiter holds a $( or a backquote, which the shell runs.
func endOfHereDocumentBodies(runes []rune, start int, documents []hereDocument) (end int, data bool) {
	end = start
	for _, document := range documents {
		ended := false
		for !ended && end < len(runes)-1 {
			lineStart := end + 1
			lineEnd := lineStart
			for lineEnd < len(runes) && runes[lineEnd] != '\n' {
				lineEnd++
			}
			end = min(lineEnd, len(runes)-1)
			line := string(runes[lineStart:lineEnd])
			if document.stripsTabs {
				line = strings.TrimLeft(line, "\t")
			}
			ended = line == document.delimiter
			runs := !document.quoted && (strings.Contains(line, "$(") || strings.Contains(line, "`"))
			if !ended && (runs || strings.HasPrefix(line, document.delimiter+")")) {
				return start, false
			}
		}
		if !ended {
			return start, false
		}
	}
	return end, true
}

// isAnchoredShellPath reports whether p names its directory independently of the current directory:
// absolute, or led by a ~ or a $ variable.
func isAnchoredShellPath(p string) bool {
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || strings.HasPrefix(p, "$")
}

// resolveShellPath lexically resolves p against dir.
// An anchored p stands as written and cleaned;
// if a .. would climb above its leading ~ or $ word, the result is ../ followed by p.
// That result lies inside no anchored root.
// A relative p joins dir; under a relative dir the result stays relative to the starting directory,
// so a result such as .. or ../x escapes it.
// A path in which a .. would remove a word holding a $ is returned uncleaned, since that word's value is unknown.
func resolveShellPath(dir, p string) string {
	if !isAnchoredShellPath(p) {
		p = dir + "/" + p
	}
	cleaned := cleanShellPath(p)
	if strings.Count(cleaned, "$") < strings.Count(p, "$") {
		return p
	}
	return cleaned
}

// cleanShellPath cleans p lexically, never letting a .. remove a leading ~ or $ word:
// a p that would climb above that word yields ../ followed by p.
func cleanShellPath(p string) string {
	if !isAnchoredShellPath(p) || strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	anchor, rest, _ := strings.Cut(p, "/")
	cleaned := path.Clean(strings.TrimLeft(rest, "/"))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "../" + p
	}
	if cleaned == "." {
		return anchor
	}
	return anchor + "/" + cleaned
}
