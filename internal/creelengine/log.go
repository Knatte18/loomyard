// log.go implements the log verb's view of the journal: the entry a journal event folds to, the filter and the query.

package creelengine

import (
	"slices"
	"time"
)

// LogEntry is one event as the log verb shows it: ids, parties, time and subject, never a body.
type LogEntry struct {
	Day      string
	Event    string
	At       time.Time
	ID       int64
	From     string
	To       string
	By       string
	Receiver string
	// Subject is a message's first line, or a text inject's text.
	Subject string
	// Command and Argument are a command inject's command, empty on every other entry.
	Command  CommandName
	Argument string
	// Kind is the kind of the message or inject a posted or carried entry records, empty on every other entry.
	Kind string
	// Reason is the stall a stalled event names.
	Reason string
	// Unread is the message ids a reminded event listed, oldest first.
	Unread []int64
	// Step is the backoff step a reminded event was sent at.
	Step int
	// ExpectReply is set on the posted or carried entry of a message that expects a reply.
	ExpectReply bool
	// ReplyTo is the id of the message a reply's posted or carried entry answers, 0 for every other entry.
	ReplyTo int64
	// Chase is the chase number a chased entry records, 0 for every other entry.
	Chase int
	// SendingHub and SendingID are the hub path and the id on it of an inbound message;
	// a dropped entry carries SendingHub and SendingShortname.
	SendingHub       string
	SendingShortname string
	SendingID        int64
	// ReceivingHub is the hub path an outbound message goes to.
	ReceivingHub string
	// RemoteID is the id the receiving hub gave a delivered outbound message.
	RemoteID int64
	// Answers is the id of the local message an outbound reply answers.
	Answers int64
	// ReceivingMachine is the machine a machine-outbound message goes to.
	// SendingMachine is the machine a machine-inbound one came from.
	ReceivingMachine string
	SendingMachine   string
	// SlackTS is the Slack timestamp a machine-delivered entry records.
	SlackTS string
}

// TypesInject reports whether the entry records an inject's line being typed into its receiver's pane:
// the sending event journaled before the typing, or the injected or unconfirmed outcome after it.
func (entry LogEntry) TypesInject() bool {
	switch entry.Event {
	case eventSending, eventInjected, eventUnconfirmed:
		return true
	}
	return false
}

// RecordsPost reports whether the entry records a message being posted from its From to its To.
func (entry LogEntry) RecordsPost() bool {
	return entry.Event == eventPosted
}

// RecordsRead reports whether the entry records its message being read by the holder the entry's To names.
func (entry LogEntry) RecordsRead() bool {
	return entry.Event == eventRead
}

// LogFilter narrows the log; a zero field filters nothing.
type LogFilter struct {
	ID    int64
	From  string
	To    string
	Since time.Time
}

// Log returns the journal events matching the filter, oldest first.
// Each event carries its ids, parties, time and subject, and never a body.
// The id filter also keeps an event whose unread ids hold the id, such as a reminder.
func (s *Store) Log(filter LogFilter) []LogEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	var entries []LogEntry
	for _, entry := range s.state.events {
		if (filter.ID == 0 || entry.ID == filter.ID || slices.Contains(entry.Unread, filter.ID)) &&
			(filter.From == "" || entry.From == filter.From) &&
			(filter.To == "" || entry.To == filter.To) &&
			(filter.Since.IsZero() || !entry.At.Before(filter.Since)) {
			entries = append(entries, entry)
		}
	}
	return entries
}
