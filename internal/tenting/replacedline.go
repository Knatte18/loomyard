// replacedline.go reads, from a captured pane, tenter's line ending a start over a read-only path replaced from outside.

package tenting

import (
	"fmt"
	"strings"
)

// replacedPathLine is the line tenter prints when it ends a start.
// A process outside the start replaced, removed or renamed the read-only path the verb names.
// The line opens with Program, after HostCommand when lym mounts tenter, which the white-space-free match tolerates.
const replacedPathLine = Program + ": a process outside the start replaced, removed or renamed %s, " +
	"a read-only path or pin, so its mount no longer holds; the start is ended"

// EndedOnReplacedPath reports whether screen, the captured text of a pane that ran a start, holds tenter's end line.
// tenter prints that line when a process outside the start replaced, removed or renamed path.
// A pane wraps a long line over several rows, so the match ignores white space.
func EndedOnReplacedPath(screen, path string) bool {
	return strings.Contains(withoutSpace(screen), withoutSpace(fmt.Sprintf(replacedPathLine, path)))
}

// withoutSpace returns s with every run of white space removed.
func withoutSpace(s string) string {
	return strings.Join(strings.Fields(s), "")
}
