// tenterlines.go filters the lines tenter prints about a start before they reach the start's standard error.

package tenting

import (
	"bytes"
	"io"
	"regexp"
)

// skippedReadOnlyLine matches the line tenter prints for a read-only entry under `missing: skip` whose path is absent.
var skippedReadOnlyLine = regexp.MustCompile(`^` + regexp.QuoteMeta(HostCommand+" "+Program+": the read-only path ") +
	`\S+ names .*, which matches no existing path; it is skipped, and nothing keeps it read-only\n?$`)

// WithoutSkippedReadOnlyLines returns a writer that passes on to w each line written to it but one.
// It drops the line tenter prints for a read-only entry under `missing: skip` whose path is absent.
// Such an entry names a path the policy expects may be absent, such as a worktree's .claude,
// so the line tells nothing the policy does not, and tenter prints it again at every start.
// It judges each line a Write holds whole; a line split across two Writes is passed on.
func WithoutSkippedReadOnlyLines(w io.Writer) io.Writer {
	return skippedReadOnlyFilter{w: w}
}

// skippedReadOnlyFilter is the writer WithoutSkippedReadOnlyLines returns.
type skippedReadOnlyFilter struct {
	w io.Writer
}

// Write implements io.Writer, dropping each whole line skippedReadOnlyLine matches.
func (f skippedReadOnlyFilter) Write(p []byte) (int, error) {
	var kept []byte
	for line := range bytes.Lines(p) {
		if !skippedReadOnlyLine.Match(line) {
			kept = append(kept, line...)
		}
	}
	if len(kept) > 0 {
		if _, err := f.w.Write(kept); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}
