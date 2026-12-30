// exitcodecounter.go holds the counter of a tier judged by its command's exit code alone.
// Such a command is a build, a linter or a spelling check, whose output reports no count of tests.

package gatecli

import (
	"io"
	"slices"
	"strings"
)

// lastLines are the last non-empty lines of an output, trimmed, at most unparsedLines of them.
type lastLines []string

// add takes up line as the output's latest, unless it is blank.
func (l *lastLines) add(line []byte) {
	if text := strings.TrimSpace(string(line)); text != "" {
		*l = append(*l, text)
		*l = (*l)[max(0, len(*l)-unparsedLines):]
	}
}

// exitCodeCounter passes every line through and counts no test.
// It keeps the last lines of the output, where a failing command states why it failed.
type exitCodeCounter struct {
	lines  lineReader
	latest lastLines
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
	c.latest.add(line)
	return c.lines.passThrough(line, terminated)
}
