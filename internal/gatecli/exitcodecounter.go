// exitcodecounter.go holds the counter of a tier judged by its command's exit code alone.
// Such a command is a build, a linter or a spelling check, whose output reports no count of tests.

package gatecli

import (
	"io"
	"slices"
	"strings"
)

// exitCodeCounter passes every line through and counts no test.
// It keeps the last lines of the output, where a failing command states why it failed.
type exitCodeCounter struct {
	lines lineReader
	// latest are the last non-empty lines, trimmed, at most unparsedLines of them.
	latest []string
}

// newExitCodeCounter returns a counter that writes the tier's text output to out.
func newExitCodeCounter(out io.Writer) *exitCodeCounter {
	c := &exitCodeCounter{}
	c.lines = lineReader{out: out, handle: c.handle}
	return c
}

// Write implements io.Writer.
func (c *exitCodeCounter) Write(p []byte) (int, error) { return c.lines.Write(p) }

func (c *exitCodeCounter) Flush() error { return c.lines.Flush() }

// Counts returns zeros: the output reports no count.
func (c *exitCodeCounter) Counts() tierCounts { return tierCounts{} }

// result returns the last non-empty lines of the output so far.
func (c *exitCodeCounter) result() counterResult {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return counterResult{unparsed: slices.Clone(c.latest)}
}

// handle keeps line among the latest and passes it through.
// The caller must hold the line reader's lock.
func (c *exitCodeCounter) handle(line []byte, terminated bool) error {
	if text := strings.TrimSpace(string(line)); text != "" {
		c.latest = append(c.latest, text)
		c.latest = c.latest[max(0, len(c.latest)-unparsedLines):]
	}
	return c.lines.passThrough(line, terminated)
}
