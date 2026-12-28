// exitcodecounter.go holds the counter of a tier judged by its command's exit code alone.
// Such a command is a build, a linter or a spelling check, whose output reports no count of tests.

package gatecli

import (
	"io"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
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

// TestsRun returns nil: the output names no package.
func (c *exitCodeCounter) TestsRun() map[string]int { return nil }

// Launches returns nil: the output names no package.
func (c *exitCodeCounter) Launches() []gateslot.PackageLaunch { return nil }

// Started returns zeros: the output reports no start of a test.
func (c *exitCodeCounter) Started() (tests, binaries int) { return 0, 0 }

// PackageTimes returns nil: the output names no package.
func (c *exitCodeCounter) PackageTimes() map[string]packageTime { return nil }

// Failures returns nil: the output names no test.
func (c *exitCodeCounter) Failures() []runFailure { return nil }

// Unparsed returns the last non-empty lines of the output so far.
func (c *exitCodeCounter) Unparsed() []string {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	return slices.Clone(c.latest)
}

// Unfinished returns nil: the output reports no start of a test.
func (c *exitCodeCounter) Unfinished() map[string][]string { return nil }

// ToolSkips returns nil: the output names no test.
func (c *exitCodeCounter) ToolSkips() []toolSkip { return nil }

// Outcomes returns nil: the output names no test.
func (c *exitCodeCounter) Outcomes() map[testKey]tierCounts { return nil }

// handle keeps line among the latest and passes it through.
// The caller must hold the line reader's lock.
func (c *exitCodeCounter) handle(line []byte, terminated bool) error {
	if text := strings.TrimSpace(string(line)); text != "" {
		c.latest = append(c.latest, text)
		c.latest = c.latest[max(0, len(c.latest)-unparsedLines):]
	}
	return c.lines.passThrough(line, terminated)
}
