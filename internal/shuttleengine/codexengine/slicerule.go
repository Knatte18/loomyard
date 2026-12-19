// slicerule.go decides why a line-range read breaks the batching rules, from facts about the read and its file.

package codexengine

import (
	"fmt"
	"time"
)

// sliceFacts is what is known about a line-range read and the file it names.
type sliceFacts struct {
	// recorded reports whether the read's item is in the rollout.
	recorded bool
	// resolved reports whether the file's path resolved against the read's cwd.
	resolved bool
	// linesKnown reports whether the file's lines could be counted.
	linesKnown bool
	// lines is the file's line count, counted no further than the slice lines.
	lines int
	// statted reports whether the file could be statted.
	statted bool
	// modTime is the file's last modification time.
	modTime time.Time
	// lastReadAt is the start of the latest earlier exec cell whose shell call read the file.
	// It is zero when no cell read it or that cell's time is unknown.
	lastReadAt time.Time
}

// sliceReason returns why the line-range read f describes breaks the rule, or "" when it does not:
// the file holds fewer than the settings' slice lines, or it is not modified since the latest earlier read.
// An unrecorded read, an unresolved path and a file whose lines cannot be counted are no breach.
// A long file that cannot be statted is no breach either.
func sliceReason(settings BatchingNudgeConfig, f sliceFacts) string {
	if !f.recorded || !f.resolved || !f.linesKnown {
		return ""
	}
	if f.lines < settings.SliceLines {
		return fmt.Sprintf(sliceShortReason, settings.SliceLines)
	}
	if !f.statted || f.lastReadAt.IsZero() || f.modTime.After(f.lastReadAt) {
		return ""
	}
	return sliceReadReason
}
