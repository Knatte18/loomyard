// configparse.go parses one git config file as git reads it, and keeps each file's parse while the file stands.
// It also reads a config boolean and splits a key into its section, subsection and variable.

package dotgit

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// configLine is one key a config file sets, before any include is followed.
// key is the section and variable lower-cased, with the subsection as written between them.
// hasValue is unset for a key written with no `=`, which git reads as true.
type configLine struct {
	key, value string
	hasValue   bool
}

// errConfigSyntax is wrapped by every parse failure: content git refuses as a bad config line.
var errConfigSyntax = errors.New("bad config line")

// utf8BOM is the byte order mark git skips at the start of a config file.
const utf8BOM = "\xef\xbb\xbf"

// configScanner reads a config file's bytes one at a time, as git does.
// A CRLF reads as one newline, and the end of the content reads as a newline with eof set.
// readsApart is set once the content holds a construct git releases read differently.
type configScanner struct {
	content    []byte
	at         int
	eof        bool
	readsApart bool
}

// next returns the next byte.
func (s *configScanner) next() byte {
	if s.at >= len(s.content) {
		s.eof = true
		return '\n'
	}
	c := s.content[s.at]
	s.at++
	if c == '\r' && s.at < len(s.content) && s.content[s.at] == '\n' {
		s.at++
		return '\n'
	}
	return c
}

// parseConfig parses the content of one config file into the keys it sets, in order.
// It fails for content git refuses.
// Content git accepts but its releases read differently parses with readsApart set:
// an unquoted value with whitespace other than a space between its words, and a NUL byte.
func parseConfig(content []byte) (configFileParse, error) {
	if rest, found := bytes.CutPrefix(content, []byte(utf8BOM)); found {
		content = rest
	} else if len(content) > 0 && content[0] == utf8BOM[0] {
		return configFileParse{}, fmt.Errorf("%w: a partial byte order mark", errConfigSyntax)
	}
	s := &configScanner{content: content, readsApart: bytes.IndexByte(content, 0) >= 0}
	var lines []configLine
	base := ""
	comment := false
	for {
		c := s.next()
		switch {
		case c == '\n':
			if s.eof {
				return configFileParse{lines: lines, readsApart: s.readsApart}, nil
			}
			comment = false
		case comment, isConfigSpace(c):
		case c == '#', c == ';':
			comment = true
		case c == '[':
			header, err := s.sectionHeader()
			if err != nil {
				return configFileParse{}, err
			}
			base = header + "."
		case !isASCIILetter(c):
			return configFileParse{}, fmt.Errorf("%w: %q opens no key", errConfigSyntax, c)
		case base == "":
			return configFileParse{}, fmt.Errorf("%w: a key before any section", errConfigSyntax)
		default:
			line, err := s.keyLine(base, c)
			if err != nil {
				return configFileParse{}, err
			}
			lines = append(lines, line)
		}
	}
}

// sectionHeader reads a section header after its `[`, and returns the section, with its subsection when it has one.
// A `[section "subsection"]` keeps the subsection as written, its backslashes escaping the next byte.
// A `[section.subsection]` lower-cases the whole name.
func (s *configScanner) sectionHeader() (string, error) {
	var name []byte
	for {
		c := s.next()
		switch {
		case s.eof:
			return "", fmt.Errorf("%w: an unclosed section header", errConfigSyntax)
		case c == ']':
			if len(name) == 0 {
				return "", fmt.Errorf("%w: an empty section header", errConfigSyntax)
			}
			return string(name), nil
		case isConfigSpace(c):
			return s.subsectionHeader(name, c)
		case !isConfigKeyByte(c) && c != '.':
			return "", fmt.Errorf("%w: %q in a section name", errConfigSyntax, c)
		}
		name = append(name, lowerASCII(c))
	}
}

// subsectionHeader reads the quoted subsection of a header whose section is name, from the whitespace c after the name.
func (s *configScanner) subsectionHeader(name []byte, c byte) (string, error) {
	incomplete := fmt.Errorf("%w: an incomplete section header", errConfigSyntax)
	for {
		if c == '\n' {
			return "", incomplete
		}
		c = s.next()
		if !isConfigSpace(c) {
			break
		}
	}
	if c != '"' {
		return "", fmt.Errorf("%w: a section header whose subsection is unquoted", errConfigSyntax)
	}
	name = append(name, '.')
	for {
		c = s.next()
		if c == '\n' {
			return "", incomplete
		}
		if c == '"' {
			break
		}
		if c == '\\' {
			if c = s.next(); c == '\n' {
				return "", incomplete
			}
		}
		name = append(name, c)
	}
	if s.next() != ']' {
		return "", fmt.Errorf("%w: a section header that does not close after its subsection", errConfigSyntax)
	}
	return string(name), nil
}

// keyLine reads a key whose first byte is first, and its value when an `=` follows, under the section base.
func (s *configScanner) keyLine(base string, first byte) (configLine, error) {
	name := []byte{lowerASCII(first)}
	c := s.next()
	for !s.eof && isConfigKeyByte(c) {
		name = append(name, lowerASCII(c))
		c = s.next()
	}
	for c == ' ' || c == '\t' {
		c = s.next()
	}
	line := configLine{key: base + string(name)}
	if c == '\n' {
		return line, nil
	}
	if c != '=' {
		return configLine{}, fmt.Errorf("%w: key %s is followed by %q, not =", errConfigSyntax, line.key, c)
	}
	value, err := s.value()
	if err != nil {
		return configLine{}, fmt.Errorf("key %s: %w", line.key, err)
	}
	line.value, line.hasValue = value, true
	return line, nil
}

// value reads a value up to the end of its line.
// Leading and trailing whitespace outside quotes is dropped, and a `#` or `;` outside quotes opens a comment.
// Double quotes are dropped, and a backslash escapes a newline, t, b, n, a backslash or a double quote.
// A whitespace byte other than a space between two words of an unquoted value is kept, and sets readsApart.
func (s *configScanner) value() (string, error) {
	var value []byte
	quote, comment := false, false
	// pending counts the unquoted whitespace bytes kept since the last other byte; they are dropped at the end of the line.
	pending, pendingOther := 0, false
	for {
		c := s.next()
		if c == '\n' {
			if quote {
				return "", fmt.Errorf("%w: an unclosed quote", errConfigSyntax)
			}
			return string(value[:len(value)-pending]), nil
		}
		if comment {
			continue
		}
		if isConfigSpace(c) && !quote {
			if len(value) > 0 {
				value = append(value, c)
				pending++
				pendingOther = pendingOther || c != ' '
			}
			continue
		}
		if !quote && (c == ';' || c == '#') {
			comment = true
			continue
		}
		if pendingOther {
			s.readsApart = true
		}
		pending, pendingOther = 0, false
		switch c {
		case '\\':
			c = s.next()
			switch c {
			case '\n':
				continue
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'n':
				c = '\n'
			case '\\', '"':
			default:
				return "", fmt.Errorf("%w: an unknown escape \\%c", errConfigSyntax, c)
			}
		case '"':
			quote = !quote
			continue
		}
		value = append(value, c)
	}
}

// isConfigSpace reports whether c is whitespace as git's config reader sees it.
func isConfigSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	}
	return false
}

// isConfigKeyByte reports whether c may stand in a key or a section name: a letter, a digit or a dash.
func isConfigKeyByte(c byte) bool {
	return isASCIILetter(c) || ('0' <= c && c <= '9') || c == '-'
}

// isASCIILetter reports whether c is an ASCII letter.
func isASCIILetter(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// ParseConfigBool reads a config boolean as git does.
// A key written with no value is true.
// true, yes and on are true, and false, no, off and the empty value are false, in any case.
// A decimal integer is true unless it is zero.
// It fails for any other value, which git refuses.
func ParseConfigBool(value string, hasValue bool) (bool, error) {
	if !hasValue {
		return true, nil
	}
	switch strings.ToLower(value) {
	case "true", "yes", "on":
		return true, nil
	case "false", "no", "off", "":
		return false, nil
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return false, fmt.Errorf("dotgit: %q is no config boolean", value)
	}
	return number != 0, nil
}

// SplitConfigKey splits a key as a config listing spells it into its section, subsection and variable.
// The section runs to the first dot and the variable from the last.
// hasSubsection is set when a subsection stands between them.
func SplitConfigKey(key string) (section, subsection, variable string, hasSubsection bool) {
	first, last := strings.IndexByte(key, '.'), strings.LastIndexByte(key, '.')
	if first < 0 {
		return key, "", "", false
	}
	if first == last {
		return key[:first], "", key[last+1:], false
	}
	return key[:first], key[first+1 : last], key[last+1:], true
}

// configFileParse is the parse of one config file.
// readsApart is set for a file holding a construct git accepts but its releases read differently,
// so a listing of the config leaves such a file to git.
// A read of a few settings the construct cannot reach ignores it.
type configFileParse struct {
	lines      []configLine
	readsApart bool
}

// parsedConfigFile is one config file's parse, kept with what the file looked like before it was read.
type parsedConfigFile struct {
	info  os.FileInfo
	parse configFileParse
}

// configFileParses keeps the parse of each config file read, by its path; it is safe for concurrent use.
var configFileParses = struct {
	sync.Mutex
	byPath map[string]parsedConfigFile
}{byPath: map[string]parsedConfigFile{}}

// readConfigFile returns the keys the config file at path sets, following no include.
// found is false for a path that names no file, which git skips.
// A file's parse stands while it keeps its identity, size and modification time,
// so a config file every worktree of a repository reads is parsed once for all of them.
// It fails with the stat or read error, or for content parseConfig refuses.
func readConfigFile(path string) (parse configFileParse, found bool, err error) {
	info, err := os.Stat(path)
	if isMissing(err) {
		return configFileParse{}, false, nil
	}
	if err != nil {
		return configFileParse{}, false, err
	}
	configFileParses.Lock()
	kept, keptFound := configFileParses.byPath[path]
	configFileParses.Unlock()
	if keptFound && os.SameFile(kept.info, info) && kept.info.Size() == info.Size() && kept.info.ModTime().Equal(info.ModTime()) {
		return kept.parse, true, nil
	}
	content, err := os.ReadFile(path)
	if isMissing(err) {
		return configFileParse{}, false, nil
	}
	if err != nil {
		return configFileParse{}, false, err
	}
	parse, err = parseConfig(content)
	if err != nil {
		return configFileParse{}, true, fmt.Errorf("dotgit: %s: %w", path, err)
	}
	configFileParses.Lock()
	configFileParses.byPath[path] = parsedConfigFile{info: info, parse: parse}
	configFileParses.Unlock()
	return parse, true, nil
}

// isMissing reports whether err says a path names no file, as git's skip of an absent config file reads it.
func isMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
