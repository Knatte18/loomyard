// breach.go decides which batching rule a message breaks.
// It goes by the kinds of the chain's messages and by facts about a file the message reads a part of.

package batchingnudge

import (
	"fmt"
	"time"
)

// Kind classes a message by the calls a batching breach is made of.
type Kind int

const (
	// KindOther is a message that holds no call, or calls that make no chain.
	KindOther Kind = iota
	// KindLookup is a message that holds exactly one lookup call and nothing else.
	KindLookup
	// KindEdits is a message that holds only edits.
	KindEdits
)

// Lines are an engine's nudge lines, one format per breach.
type Lines struct {
	// LookupChain and EditChain each take the number of messages in the chain.
	LookupChain, EditChain string
	// ReadSlice takes the file read and why reading a part of it is a breach.
	ReadSlice string
}

// Message is the message a judged call belongs to, at index Current of its chain.
type Message struct {
	Current int
	// KindAt returns the kind of the chain's message at an index from 0 to Current.
	KindAt func(index int) Kind
	// SliceBreach returns the file the call reads a part of and why that is a breach, with an empty reason for none.
	// It is nil for a call that reads no part of a file.
	SliceBreach func() (file, reason string)
}

// FirstBreach returns the line for the first breach m makes, or "" for none.
// The order is a single-lookup chain, a read slice, then an edit-only chain, each only while settings switch it on.
func (l Lines) FirstBreach(settings Config, m Message) string {
	kind := m.KindAt(m.Current)
	if settings.LookupChain && kind == KindLookup {
		if run := m.runLength(); run >= settings.LookupRun {
			return fmt.Sprintf(l.LookupChain, run)
		}
	}
	if settings.ReadSlice && m.SliceBreach != nil {
		if file, reason := m.SliceBreach(); reason != "" {
			return fmt.Sprintf(l.ReadSlice, file, reason)
		}
	}
	if settings.EditChain && kind == KindEdits {
		if run := m.runLength(); run >= settings.EditRun {
			return fmt.Sprintf(l.EditChain, run)
		}
	}
	return ""
}

// runLength counts the consecutive messages of m's own kind that end at m.
func (m Message) runLength() int {
	kind, run := m.KindAt(m.Current), 0
	for i := m.Current; i >= 0 && m.KindAt(i) == kind; i-- {
		run++
	}
	return run
}

// The reasons reading a part of a file is a breach.
const (
	// SliceShortReason takes the number of lines under which a file is read whole.
	SliceShortReason = "a file under %d lines"
	SliceReadReason  = "a file you already read that has not changed since"
)

// SliceFacts is what is known about a file that a call reads a part of.
type SliceFacts struct {
	// LinesKnown is false for a file whose lines could not be counted.
	LinesKnown bool
	// Lines is the file's line count, counted no further than the settings' slice lines.
	Lines   int
	Statted bool
	ModTime time.Time
	// LastReadAt is the time of the latest earlier message that read the file.
	// It is zero when no message read it or that message's time is unknown.
	LastReadAt time.Time
}

// SliceReason returns why reading a part of the file f describes is a breach, or "" when it is none:
// the file holds fewer than the settings' slice lines, or it is not modified since the latest earlier read.
// A file whose lines cannot be counted is no breach, and neither is a long file that cannot be statted.
func (c Config) SliceReason(f SliceFacts) string {
	if !f.LinesKnown {
		return ""
	}
	if f.Lines < c.SliceLines {
		return fmt.Sprintf(SliceShortReason, c.SliceLines)
	}
	if !f.Statted || f.LastReadAt.IsZero() || f.ModTime.After(f.LastReadAt) {
		return ""
	}
	return SliceReadReason
}
