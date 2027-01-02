// shellwords.go reads a Bash command of a fork, a subagent or the session.
// It splits the command into segments of words and resolves a shell path lexically.
// It expands no variable, so the value of a word holding one is unknown.

package burlerengine

import (
	"path"
	"slices"
	"strings"
)

// shellCommandPrefixes holds the words that may stand before the name of the command a segment runs.
var shellCommandPrefixes = []string{"!", "time", "if", "then", "elif", "else", "while", "until", "do", "{", "builtin", "command"}

// shellCodeRunners holds the command names that may run the text they read as shell code.
var shellCodeRunners = []string{
	"sh", "bash", "dash", "zsh", "ksh", "mksh", "ash", "csh", "tcsh", "fish", "busybox",
	"su", "ssh", "parallel", "eval", "source", ".",
}

// shellCommandWrappers holds the command names that run one of their arguments as a command.
var shellCommandWrappers = []string{"sudo", "doas", "env", "exec", "nohup", "nice", "setsid", "stdbuf", "timeout", "xargs"}

// hereDocument is a here-document that a line of a command opens;
// its body follows the line.
type hereDocument struct {
	// delimiter is the word that ends the body, with its quotes removed.
	delimiter string
	// quoted reports whether the delimiter was quoted or escaped, so the shell expands nothing in the body.
	quoted bool
	// stripsTabs reports whether <<- opened it, so the shell ignores the leading tabs of each body line.
	stripsTabs bool
}

// isPrefixAssignment reports whether word sets a variable when it stands before a command name.
func isPrefixAssignment(word string) bool {
	name, _, assigns := strings.Cut(word, "=")
	name = strings.TrimSuffix(name, "+")
	if !assigns || name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		if b != '_' && (b < 'a' || b > 'z') && (b < 'A' || b > 'Z') && (i == 0 || b < '0' || b > '9') {
			return false
		}
	}
	return true
}

// isUnexpandedShellWord reports whether word holds a $ or a backquote, so the value the shell gives it is unknown.
func isUnexpandedShellWord(word string) bool {
	return strings.ContainsAny(word, "$`")
}

// splitShellSegments splits cmd into segments at unquoted ;, &, &&, |, || and newlines, each segment a list of words.
// A single or double quoted run is part of one word with its quotes removed.
// An unquoted < or > redirection is no word.
// The operator, its target word, and any unquoted file-descriptor number before it are dropped;
// an & after the operator is dropped too, so 2>/dev/null is never read as an operand.
// A backslash-newline pair is removed, so a continued line stays in its segment.
// A # at the start of a word comments out the rest of its line.
// Any other backslash outside quotes escapes the next character, so an escaped quote opens no quoted run.
// Inside double quotes it does so only before a $, a backquote, a double quote or a backslash, and stays otherwise.
// A here-document's body is data and yields no segment.
// Every body of the command splits into segments like any other line in three cases.
// First, the command may run shell code outside the bodies, or output goes to a >( ) process.
// Second, a body with an unquoted delimiter holds a $( or a backquote.
// Third, a body has no line equal to its delimiter, or has a line that opens with the delimiter and a ).
// A << inside (( )) is a shift and opens no here-document.
// bodiesFrom is the index of the first segment that may be a here-document's text read as a command:
// every segment after the line that opens the first here-document whose body was split.
// It is the number of segments when no body was split.
// targets holds, for each segment, the words its output redirections name.
func splitShellSegments(cmd string) (segments, targets [][]string, bodiesFrom int) {
	// The runner may stand on any line, so the whole command is split before the bodies' fate is known.
	if segments, targets, _, allData := splitShellText(cmd, true); allData && !mayRunShellCode(segments) {
		return segments, targets, len(segments)
	}
	segments, targets, bodiesFrom, _ = splitShellText(cmd, false)
	return segments, targets, bodiesFrom
}

// splitShellText splits cmd into segments.
// It leaves out here-document bodies when skipsBodies is set, and reads them as lines of commands otherwise.
// bodiesFrom is the number of segments up to the end of the first line that opens a here-document it reads,
// and the number of all segments when there is none.
// allData is false when it was to leave out a body that the shell may not read as data alone.
// It is also false when output goes to a >( ) process, which may read a body as commands.
// targets holds, for each segment, the words its output redirections name.
// A duplicated or closed file descriptor, as in 2>&1 and >&-, is no target.
func splitShellText(cmd string, skipsBodies bool) (segments, targets [][]string, bodiesFrom int, allData bool) {
	bodiesFrom = -1
	var words, written []string
	// writesNextWord reports whether the next word is the target of an output redirection.
	writesNextWord := false
	var word strings.Builder
	inWord := false
	wordQuoted := false
	var quote rune
	dropNextWord := false
	// writesToProcess reports whether a >( ) process substitution takes output, whose command is dropped as a target.
	writesToProcess := false
	// hereDocuments holds the here-documents the current line opened, in order.
	var hereDocuments []hereDocument
	// readsDelimiter reports whether the next word is a here-document's delimiter, and stripsTabs whether <<- opened it.
	readsDelimiter, stripsTabs := false, false
	// arithmetic counts the (( pairs left open, inside which << is a shift.
	arithmetic := 0
	resetWord := func() {
		word.Reset()
		inWord = false
		wordQuoted = false
	}
	endWord := func() {
		if inWord {
			if readsDelimiter {
				hereDocuments = append(hereDocuments, hereDocument{delimiter: word.String(), quoted: wordQuoted, stripsTabs: stripsTabs})
				readsDelimiter = false
			}
			switch {
			case !dropNextWord:
				words = append(words, word.String())
			case writesNextWord:
				written = append(written, word.String())
			}
			dropNextWord = false
			resetWord()
		}
	}
	endSegment := func() {
		endWord()
		dropNextWord = false
		readsDelimiter = false
		segments, targets = append(segments, words), append(targets, written)
		words, written = nil, nil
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
			if runes[i] == '\n' {
				continue
			}
			if !strings.ContainsRune("$`\"\\", runes[i]) {
				word.WriteRune('\\')
			}
			word.WriteRune(runes[i])
		case quote != 0:
			if r == quote {
				quote = 0
				continue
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
			opensHereDocument := r == '<' && follows(i, '<') && !follows(i+1, '<') && arithmetic == 0
			for follows(i, '<') || follows(i, '>') {
				i++
			}
			// >| overrides noclobber and is no pipe.
			if runes[i] == '>' && follows(i, '|') {
				i++
			}
			duplicates := false
			if follows(i, '&') {
				i++
				duplicates = i+1 < len(runes) && strings.ContainsRune("0123456789-", runes[i+1])
			}
			writesToProcess = writesToProcess || r == '>' && follows(i, '(')
			if opensHereDocument {
				readsDelimiter, stripsTabs = true, follows(i, '-')
				if stripsTabs {
					i++
				}
			}
			dropNextWord, writesNextWord = true, r == '>' && !duplicates
		case r == ';' || r == '\n':
			endSegment()
			if r != '\n' {
				continue
			}
			if skipsBodies && len(hereDocuments) > 0 {
				end, data := endOfHereDocumentBodies(runes, i, hereDocuments)
				if !data {
					return nil, nil, 0, false
				}
				i = end
			}
			if !skipsBodies && len(hereDocuments) > 0 && bodiesFrom < 0 {
				bodiesFrom = len(segments)
			}
			hereDocuments = nil
		case r == '&' && follows(i, '>'):
			// &> redirects both output streams and ends no segment.
			endWord()
		case r == '&' || r == '|':
			endSegment()
			if follows(i, r) || r == '|' && follows(i, '&') {
				i++
			}
		case r == ' ' || r == '\t' || r == '\r':
			endWord()
		default:
			switch {
			case r == '(' && follows(i, '('):
				arithmetic++
			case r == ')' && follows(i, ')') && arithmetic > 0:
				arithmetic--
			}
			word.WriteRune(r)
			inWord = true
		}
	}
	endSegment()
	if bodiesFrom < 0 {
		bodiesFrom = len(segments)
	}
	return segments, targets, bodiesFrom, !writesToProcess
}

// mayRunShellCode reports whether a command of segments may run a here-document's body as shell code.
// It may when a word names a shell-code runner, bare or behind a directory path.
// A . counts only as a command name or before a word that is no option, so the directory in find . -name does not.
// It may also when a command name holds a $ or backquote, so its value is unknown.
// Behind a wrapper such as sudo or env, every word may be the command name.
// It may also when sudo or doas has an option holding s or i, which may start a shell.
func mayRunShellCode(segments [][]string) bool {
	for _, words := range segments {
		for len(words) > 0 && (strings.Trim(words[0], "(`") == "" ||
			slices.Contains(shellCommandPrefixes, words[0]) || isPrefixAssignment(words[0])) {
			words = words[1:]
		}
		if len(words) == 0 {
			continue
		}
		names := words[:1]
		command := path.Base(strings.TrimLeft(words[0], "(`"))
		if slices.Contains(shellCommandWrappers, command) {
			names = words
		}
		if slices.ContainsFunc(names, isUnexpandedShellWord) {
			return true
		}
		if (command == "sudo" || command == "doas") && slices.ContainsFunc(words[1:], mayStartShell) {
			return true
		}
		for i, word := range words {
			sources := i < len(names) || i+1 < len(words) && !strings.HasPrefix(words[i+1], "-")
			if namesShellCodeRunner(word) && (word != "." || sources) {
				return true
			}
		}
	}
	return false
}

// mayStartShell reports whether word is an option holding s or i, the letters by which sudo and doas start a shell.
func mayStartShell(word string) bool {
	return strings.HasPrefix(word, "-") && strings.ContainsAny(word, "si")
}

// namesShellCodeRunner reports whether word names a shell-code runner.
// The name may be bare, behind a directory path or glued to a parenthesis or a backquote.
func namesShellCodeRunner(word string) bool {
	pieces := strings.FieldsFunc(word, func(r rune) bool { return r == '(' || r == ')' || r == '`' })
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

// resolveShellPath lexically resolves p against dir, a result of its own or "." for the command's starting directory.
// known is false when p holds a $ or a backquote, or when a .. follows a leading ~.
func resolveShellPath(dir, p string) (resolved string, known bool) {
	if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "~") {
		p = dir + "/" + p
	}
	if isUnexpandedShellWord(p) || strings.HasPrefix(p, "~") && strings.Contains(p, "..") {
		return "", false
	}
	return path.Clean(p), true
}
