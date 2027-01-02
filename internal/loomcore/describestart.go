// describestart.go decides whether the change description a run holds may be the text of a Describe session.

package loomcore

import "time"

// DescribeStartEntry is one entry of a run's history, as far as the description's author depends on it.
type DescribeStartEntry struct {
	// At is the entry's time in RFC 3339.
	At string
	// WriterSpawn reports that the entry records a darn writer spawn that did work.
	WriterSpawn bool
	Describe    bool
	Goto        bool
}

// DescribeMayHaveRewritten reports whether a Describe session may have written one of the files last written at written.
// history is the run's, oldest first, and written holds the times of the change description and its archived copies.
// Take the first time after the latest writer that the run reached Describe or was sent to a step.
// A file last written before that is not such a text.
// A history that holds no time to compare with counts every file as one.
func DescribeMayHaveRewritten(history []DescribeStartEntry, written []time.Time) bool {
	cutoff, err := time.Parse(time.RFC3339, lastTimeBeforeDescribeOrGoto(history))
	if err != nil {
		return true
	}
	for _, at := range written {
		// The history holds whole seconds.
		if at.Truncate(time.Second).After(cutoff) {
			return true
		}
	}
	return false
}

// lastTimeBeforeDescribeOrGoto returns the time of the entry ahead of the latest writer's first Describe or goto entry.
// When no such entry follows that writer, that is the time of the last entry.
// It returns empty when history holds no such time.
func lastTimeBeforeDescribeOrGoto(history []DescribeStartEntry) string {
	end := len(history)
	for i := len(history) - 1; i >= 0 && !history[i].WriterSpawn; i-- {
		// A Describe session that failed with an error left no entry of its own, and a goto may have followed it.
		if history[i].Describe || history[i].Goto {
			end = i
		}
	}
	if end == 0 {
		return ""
	}
	return history[end-1].At
}
