// queued.go reads the injects that have no outcome yet: a receiver's queue and a command still pending for it.

package creelengine

import (
	"sort"
	"time"
)

// QueuedInject is one inject waiting to be typed.
type QueuedInject struct {
	ID   int64
	From string
	Text string
	// Command is the command a command inject carries, zero for a text inject.
	Command Command
	TTL     time.Duration
	// Head marks an inject queued ahead of the others by an interrupt.
	Head bool
}

// Queued returns the injects waiting for receiver in the order they will be typed:
// the interrupt-queued ones first, newest first, then the rest oldest first.
func (s *Store) Queued(receiver string) []QueuedInject {
	s.mu.Lock()
	defer s.mu.Unlock()
	var heads, rest []QueuedInject
	for _, entry := range s.state.injects {
		if entry.Receiver != receiver || entry.Outcome != injectQueued {
			continue
		}
		queued := QueuedInject{ID: entry.ID, From: entry.From, Text: entry.Text, Command: entry.Command, TTL: entry.TTL, Head: entry.Head}
		if entry.Head {
			heads = append(heads, queued)
		} else {
			rest = append(rest, queued)
		}
	}
	sort.Slice(heads, func(i, j int) bool { return heads[i].ID > heads[j].ID })
	sort.Slice(rest, func(i, j int) bool { return rest[i].ID < rest[j].ID })
	return append(heads, rest...)
}

// PendingCommand returns the id of the oldest command inject named name to receiver that has no outcome yet.
// Such an inject is queued or being typed;
// with none it returns 0.
func (s *Store) PendingCommand(receiver string, name CommandName) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var oldest int64
	for _, entry := range s.state.injects {
		if entry.Receiver != receiver || entry.Command.Name != name || (entry.Outcome != injectQueued && entry.Outcome != injectSending) {
			continue
		}
		if oldest == 0 || entry.ID < oldest {
			oldest = entry.ID
		}
	}
	return oldest
}
