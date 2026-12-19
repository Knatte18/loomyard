// slicerule.go decides why a sliced Read breaks the batching rules, from facts about the file and its earlier reads.

package claudeengine

import (
	"fmt"
	"time"
)

// sliceFacts is what is known about the file a sliced Read names.
type sliceFacts struct {
	// linesKnown reports whether the file's lines could be counted.
	linesKnown bool
	// lines is the file's line count, counted no further than the slice lines.
	lines int
	// statted reports whether the file could be statted.
	statted bool
	// modTime is the file's last modification time.
	modTime time.Time
	// lastReadAt is the time of the latest earlier message that read the file.
	// It is zero when no message read it or that message's time is unknown.
	lastReadAt time.Time
}

// sliceReason returns why a sliced Read of the file f describes breaks the rule, or "" when it does not:
// the file holds fewer than the settings' slice lines, or it is not modified since the latest earlier read.
// A file whose lines cannot be counted is no breach, and neither is a long file that cannot be statted.
func sliceReason(settings BatchingNudgeConfig, f sliceFacts) string {
	if !f.linesKnown {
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
