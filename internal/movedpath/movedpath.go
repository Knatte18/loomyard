// Package movedpath rewrites the paths that text and JSON hold into a folder that was moved.
//
// A path is rewritten only where the folder's whole path stands,
// so a neighbour whose path merely begins the same is left as it is.
// A neighbour whose name goes on with a space is not told apart, since a space also ends an unquoted path.
// Rewriting a second time changes nothing.
package movedpath

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

// Move is a folder's move from its former path to its present one.
type Move struct {
	former []string
	path   string
}

// New returns the move of a folder to path, an absolute path.
// former holds each absolute spelling of the path the folder had.
// path holds a single quote only where every former path does.
func New(former []string, path string) Move {
	return Move{former: slices.Clone(former), path: path}
}

// Path returns the folder's present path.
func (m Move) Path() string {
	return m.path
}

// Former returns each spelling of the path that present, the folder or a path below it, had before the move.
func (m Move) Former(present string) []string {
	below := strings.TrimPrefix(present, m.path)
	former := make([]string, 0, len(m.former))
	for _, root := range m.former {
		former = append(former, root+below)
	}
	return former
}

// Moved returns the present path of former, a path the folder or something below it had before the move.
// It reports false for a path that lay outside the folder.
func (m Move) Moved(former string) (string, bool) {
	for _, root := range m.former {
		if below, found := strings.CutPrefix(former, root); found && (below == "" || below[0] == filepath.Separator) {
			return m.path + below, true
		}
	}
	return former, false
}

// InText returns text with every path into the folder rewritten, the paths in a single-quoted shell word included.
func (m Move) InText(text string) string {
	for _, root := range m.former {
		text = replaceWholePath(text, root, m.path)
		if inShellWord := escapeForShellWord(root); inShellWord != root {
			text = replaceWholePath(text, inShellWord, escapeForShellWord(m.path))
		}
	}
	return text
}

// escapeForShellWord returns path as it is spelled inside a single-quoted shell word.
func escapeForShellWord(path string) string {
	return strings.ReplaceAll(path, "'", `'\''`)
}

// InJSON returns the JSON document data with every path into the folder rewritten, in its keys and its strings.
// All other bytes stay as they are.
func (m Move) InJSON(data []byte) ([]byte, error) {
	if !json.Valid(data) {
		return nil, errors.New("the file holds no valid JSON")
	}
	var rewritten bytes.Buffer
	for {
		start := bytes.IndexByte(data, '"')
		if start < 0 {
			rewritten.Write(data)
			return rewritten.Bytes(), nil
		}
		rewritten.Write(data[:start])
		length := quotedLength(data[start:])
		if err := m.writeString(&rewritten, data[start:start+length]); err != nil {
			return nil, err
		}
		data = data[start+length:]
	}
}

// writeString writes the quoted JSON string to out, with every path into the folder rewritten.
func (m Move) writeString(out *bytes.Buffer, quoted []byte) error {
	var text string
	if err := json.Unmarshal(quoted, &text); err != nil {
		return err
	}
	moved := m.InText(text)
	if moved == text {
		out.Write(quoted)
		return nil
	}
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(moved); err != nil {
		return err
	}
	// Encode ends each value with a newline.
	out.Truncate(out.Len() - 1)
	return nil
}

// quotedLength returns the length of the quoted JSON string that data begins with, its quotation marks included.
func quotedLength(data []byte) int {
	for i := 1; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(data)
}

// replaceWholePath replaces each former in text by path, where no longer name or path begins or ends around it.
func replaceWholePath(text, former, path string) string {
	var replaced strings.Builder
	from := 0
	for {
		found := strings.Index(text[from:], former)
		if found < 0 {
			break
		}
		start := from + found
		end := start + len(former)
		if (start > 0 && isNameByte(text[start-1])) || (end < len(text) && continuesName(text[end])) {
			replaced.WriteString(text[from : start+1])
			from = start + 1
			continue
		}
		// The match is the tail of a path that was rewritten before.
		if len(path) > len(former) && strings.HasSuffix(text[:end], path) {
			replaced.WriteString(text[from:end])
			from = end
			continue
		}
		replaced.WriteString(text[from:start])
		replaced.WriteString(path)
		from = end
	}
	if from == 0 {
		return text
	}
	replaced.WriteString(text[from:])
	return replaced.String()
}

// isNameByte reports whether b, standing before a path in unquoted text, makes it part of a longer name or path.
func isNameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '.' || b == '_' || b == '-' || b >= 0x80
}

// continuesName reports whether b, standing after a path in unquoted text, continues the path's last name.
func continuesName(b byte) bool {
	return isNameByte(b) || strings.IndexByte("+~@#%", b) >= 0
}
