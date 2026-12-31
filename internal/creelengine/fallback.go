// fallback.go implements the hold mark and the fallback sweep:
// a program marks the mail it tends,
// and mail a program stops tending moves to the strand it would have reached.

package creelengine

import (
	"fmt"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// Journal events of the fallback sweep.
const (
	// eventMarked records that the program in By marked the message in ID as still tended.
	eventMarked = "marked"
	// eventFellBack records that the message in ID moved from the program in By to the fallback strand in To.
	eventFellBack = "fell-back"
)

// markRefreshDivisor divides the fallback bound into the age under which a mark stands and no new mark is recorded.
const markRefreshDivisor = 4

// MarkHeld records that the program sender still tends each message in ids that it holds.
// The sender must be a program.
// A mark postpones the move of the message to its fallback strand by the fallback bound.
// A message whose last mark is younger than a quarter of the bound keeps it.
// An id the sender does not hold is skipped with no error.
func (s *Store) MarkHeld(sender Sender, ids []int64) error {
	if sender.Kind != KindProgram {
		return fmt.Errorf("creel: %s may not mark held mail, since only a program marks the mail it holds; way forward: a strand reads its mail with lym creel read", sender.Name)
	}
	return s.do(func() error {
		now := s.clock.Now()
		for _, id := range ids {
			msg := s.state.messages[id]
			if msg == nil || msg.Holder != sender.Name {
				continue
			}
			if s.fallbackAfter > 0 && !msg.Marked.IsZero() && now.Sub(msg.Marked) < s.fallbackAfter/markRefreshDivisor {
				continue
			}
			if err := s.writer.append(record{Event: eventMarked, ID: id, By: sender.Name}); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetFallbackAfter sets how long a program may leave a message that carries a fallback untended.
// Once that time has passed, the message moves to its fallback strand.
// Zero, the default, moves nothing.
func (s *Store) SetFallbackAfter(after time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fallbackAfter = after
}

// isFallbackCandidate reports whether msg is mail a program holds that carries a fallback and still stands open:
// unread, or an open question.
func isFallbackCandidate(msg *Message) bool {
	return msg.Fallback != "" && isProgramMailbox(msg.Holder) && (msg.Status == StatusUnread || isOpenQuestion(msg))
}

// fallbackPending reports whether a fallback bound is set and a fallback candidate stands.
func (s *Store) fallbackPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fallbackAfter <= 0 {
		return false
	}
	for _, msg := range s.state.messages {
		if isFallbackCandidate(msg) {
			return true
		}
	}
	return false
}

// fallBack moves each message due by now to its fallback strand under the store's mutex,
// and reports whether it moved any message.
func (s *Store) fallBack(now time.Time) bool {
	moved := false
	_ = s.do(func() error {
		moved = s.fallBackLocked(now)
		return nil
	})
	return moved
}

// fallBackLocked moves each fallback candidate whose last mark is the fallback bound or more before now.
// A candidate with no mark counts from its arrival.
// The message goes unread to its fallback strand, with the program a step on its path.
// The fallback strand is woken.
// A move to the message's own sender ends the sender's wait on the reply as returned.
// It reports whether it moved any message.
// A journal failure is only logged, and the pass stops there.
func (s *Store) fallBackLocked(now time.Time) bool {
	if s.fallbackAfter <= 0 {
		return false
	}
	var ids []int64
	for id, msg := range s.state.messages {
		if !isFallbackCandidate(msg) {
			continue
		}
		tended := msg.Posted
		if !msg.Marked.IsZero() {
			tended = msg.Marked
		}
		if now.Sub(tended) >= s.fallbackAfter {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	moved := false
	for _, id := range ids {
		msg := s.state.messages[id]
		holder, fallback := msg.Holder, msg.Fallback
		if err := s.writer.append(record{Event: eventFellBack, ID: id, By: holder, To: fallback}); err != nil {
			logger.Warn("creel sweep: could not move untended mail to its fallback strand", "id", id, "holder", holder, "error", err)
			return moved
		}
		moved = true
		if fallback == msg.From {
			s.answerLocked(waitKey{kind: waitReply, id: id}, Outcome{Kind: OutcomeReturned, Message: *msg})
		}
		_ = s.deliverMailLocked(id, fallback)
	}
	return moved
}

// applyMarked folds a mark: the message's last mark is the mark's time.
func (p *pool) applyMarked(rec record) {
	if msg := p.messages[rec.ID]; msg != nil {
		msg.Marked = rec.At
	}
}

// applyFellBack folds a move to the fallback strand.
// The strand holds the message unread,
// and the program is a step on its path.
func (p *pool) applyFellBack(rec record) {
	if msg := p.messages[rec.ID]; msg != nil {
		msg.Path = append(msg.Path, rec.By)
		msg.Holder = rec.To
		msg.Status, msg.ReadAt, msg.Marked = StatusUnread, time.Time{}, time.Time{}
	}
}
