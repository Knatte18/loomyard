// output.go writes the JSON envelope of CLI output: an ok flag with the caller's fields, an error message, or both.
// It also finds an error envelope inside text that should hold none.

package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
)

// Ok writes the supplied fields as a JSON response, and returns exit code 0.
// The fields map is modified in place: its "ok" key is set to true.
func Ok(w io.Writer, fields map[string]any) int {
	fields["ok"] = true
	data, _ := json.Marshal(fields)
	fmt.Fprintln(w, string(data))
	return 0
}

// Err writes a JSON response with ok=false and the given error message, and returns exit code 1.
// The message is trimmed of leading and trailing whitespace, so embedded tool output does not leak its formatting.
func Err(w io.Writer, msg string) int {
	return ErrFields(w, msg, nil)
}

// ErrFields writes a JSON response with ok=false, the caller's fields, and the given error message.
// It returns exit code 1,
// and it accepts a nil fields map.
// A non-nil fields map is modified in place.
// The reserved keys "ok" and "error" always win over a caller key of the same name.
// The message is trimmed of leading and trailing whitespace.
func ErrFields(w io.Writer, msg string, fields map[string]any) int {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["ok"] = false
	fields["error"] = strings.TrimSpace(msg)
	data, _ := json.Marshal(fields)
	fmt.Fprintln(w, string(data))
	return 1
}

// ErrorEnvelopeLine returns the first line of text that is a whole error envelope:
// a JSON object whose "ok" is false and whose "error" is a string.
// A line inside a closed fenced code block is never matched, so a text that quotes an envelope in a block passes.
// A fence indented four or more spaces, or by a tab, opens no block, so an envelope quoted under one is matched.
// A fence left open to the end of the text hides nothing, since an unclosed fence is likelier a typo than a quotation.
// It reports false when no line is one.
func ErrorEnvelopeLine(text string) (string, bool) {
	lines := strings.Split(text, "\n")
	fenced := codefence.Lines(lines)
	unclosed := codefence.Unclosed(lines)
	for i, line := range lines {
		inClosedBlock := fenced[i] && (unclosed < 0 || i < unclosed)
		if inClosedBlock {
			continue
		}
		if envelope, ok := envelopeOf(strings.TrimSpace(line)); ok {
			return envelope, true
		}
	}
	return "", false
}

// envelopeOf reports whether line is a whole error envelope, and returns it.
func envelopeOf(line string) (string, bool) {
	if !strings.HasPrefix(line, "{") {
		return "", false
	}
	var envelope struct {
		OK    *bool   `json:"ok"`
		Error *string `json:"error"`
	}
	if json.Unmarshal([]byte(line), &envelope) != nil {
		return "", false
	}
	if envelope.OK != nil && !*envelope.OK && envelope.Error != nil {
		return line, true
	}
	return "", false
}
