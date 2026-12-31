// `sweep.go` runs the removed-holder sweep: mail held by a strand that no reed state holds goes back along its path.
// Injects queued for that strand expire.

package creelengine

import (
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// sweepBackoffBase is the wait between sweeps after a change.
	sweepBackoffBase = 30 * time.Second
	// sweepBackoffCeiling is the longest the wait between sweeps grows to while the strand set holds.
	sweepBackoffCeiling = 50 * time.Second
	// sweepConfirmInterval is the short wait after a sweep that missed a holder for the first time.
	sweepConfirmInterval = 10 * time.Second
	// goneAfterSweeps is how many successful sweeps in a row must miss a holder before it counts as gone.
	goneAfterSweeps = 2
)

// sweeper is the memory kept between sweeps.
type sweeper struct {
	// absent counts the successful sweeps in a row that found a holder in no reed state.
	absent map[string]int
	// confirming is set from a sweep that missed a holder for the first time until the next successful listing.
	confirming bool
	names      string
	haveNames  bool
	lastError  string
	// overdueErrors holds, per sending hub, the error of the last sweep that could not tell it of its waiting mail.
	overdueErrors map[string]string
	// endErrors holds the same for the last sweep that could not tell it how its mail ended.
	endErrors map[string]string
}

// sweepLoop sweeps while a strand holds unread mail, a read message still awaiting a reply, a queued inject,
// or a strand of this hub has sent a question still open.
// It also sweeps while mail from another hub waits unread, or ended here, and its sending hub is not yet told.
// Unread mail waiting for a hub orch's strand, from a program or another hub, does not count as a strand's unread mail.
// The wait starts at sweepBackoffBase and doubles up to sweepBackoffCeiling while the strand-name set holds;
// it returns to the base on a change of that set or a failed sweep.
// A sweep that misses a holder for the first time is followed by a confirming sweep after sweepConfirmInterval.
// That confirming sweep is due whatever else would set the wait.
// A new post or inject shortens a wait to the base when more is left, and never lengthens one;
// a pending confirm keeps its deadline.
func (s *Scheduler) sweepLoop() {
	defer s.wg.Done()
	state := &sweeper{absent: map[string]int{}}
	wait := sweepBackoffBase
	var seq uint64
	// idle is set while nothing needs sweeping.
	// seq is the last mail sequence the loop has seen; a wake moves the wait only when the sequence differs from it.
	idle := true
	for {
		if !s.store.sweepNeeded() {
			idle = true
			state.confirming = false
			select {
			case <-s.sweepWake:
				wait = sweepBackoffBase
				continue
			case <-s.stop:
				return
			}
		}
		if idle {
			seq, idle = s.store.mailSequence(), false
		}
		deadline := s.clock.Now().Add(wait)
		timer := s.clock.After(wait)
	waiting:
		for {
			select {
			case <-timer:
				break waiting
			case <-s.sweepWake:
				if now := s.store.mailSequence(); now != seq {
					seq = now
					now := s.clock.Now()
					left := max(deadline.Sub(now), 0)
					switch {
					case state.confirming:
						timer = s.clock.After(left)
					case left > sweepBackoffBase:
						wait, deadline = sweepBackoffBase, now.Add(sweepBackoffBase)
						timer = s.clock.After(sweepBackoffBase)
					default:
						wait = sweepBackoffBase
					}
				}
			case <-s.stop:
				return
			}
		}
		ok, changed, firstMiss := s.sweepOnce(state)
		// After the sweep, so mail it ended is told of at once, also when the sweep could not list the strands.
		state.endErrors = s.tellSendingHubs(s.store.untoldEnds(), s.store.tellOfEnd, "its end", state.endErrors)
		switch {
		case firstMiss:
			wait, state.confirming = sweepConfirmInterval, true
		case !ok && state.confirming:
			wait = sweepConfirmInterval
		case !ok:
			wait = sweepBackoffBase
		default:
			if state.confirming {
				wait = sweepBackoffBase
			}
			state.confirming = false
			if changed {
				wait = sweepBackoffBase
			} else {
				wait = min(wait*2, sweepBackoffCeiling)
			}
		}
	}
}

// sweepOnce moves the mail a program left untended to its fallback strand.
// It also tells other hubs of their mail that waits here past the limit, and moves what the gone holders hold.
// It reports whether the listing succeeded and whether the strand-name set changed since the last successful sweep.
// It also reports whether some holder was missed for the first time.
func (s *Scheduler) sweepOnce(state *sweeper) (ok, changed, firstMiss bool) {
	s.store.fallBack(s.clock.Now())
	state.overdueErrors = s.tellSendingHubs(s.store.overdueInbound(s.clock.Now()), s.store.tellOfWait, "its wait", state.overdueErrors)
	strands, err := s.delivery.Strands()
	if err != nil {
		if state.lastError != err.Error() {
			state.lastError = err.Error()
			logger.Warn("creel sweep: could not list the hub's strands", "error", err)
		}
		return false, false, false
	}
	state.lastError = ""
	names := make([]string, len(strands))
	present := make(map[string]bool, len(strands))
	for i, strand := range strands {
		names[i] = strand.Name
		present[strand.Name] = true
	}
	sort.Strings(names)
	key := strings.Join(names, "\n")
	changed = state.haveNames && state.names != key
	state.names, state.haveNames = key, true

	holders := s.store.sweepSubjects()
	for _, holder := range holders {
		if present[holder] {
			state.absent[holder] = 0
			continue
		}
		state.absent[holder]++
		firstMiss = firstMiss || state.absent[holder] == 1
		if state.absent[holder] < goneAfterSweeps {
			continue
		}
		delete(state.absent, holder)
		if err := s.store.releaseGoneHolder(holder); err != nil {
			logger.Warn("creel sweep: could not move what a removed strand held", "holder", holder, "error", err)
		}
	}
	for holder := range state.absent {
		if !contains(holders, holder) {
			delete(state.absent, holder)
		}
	}
	return true, changed, firstMiss
}

// contains reports whether name is one of names.
func contains(names []string, name string) bool {
	for _, other := range names {
		if other == name {
			return true
		}
	}
	return false
}

// isStrandName reports whether full is a strand's name, as opposed to a program's or EXTERNAL.
func isStrandName(full string) bool {
	_, err := agentname.Parse(full)
	return err == nil
}

// sweepNeeded reports whether a strand holds unread mail, a read message still awaiting a reply, a queued inject,
// or a strand of this hub has sent a question still open.
// It also reports true while mail a program holds waits for its fallback move.
// It does the same while mail from another hub waits unread, or ended here, with its sending hub not yet told.
func (s *Store) sweepNeeded() bool {
	return len(s.sweepSubjects()) > 0 || s.fallbackPending() || s.overduePending() || s.endsPending()
}

// waitsForHubOrch reports whether msg is unforwarded unread mail to an orch of this hub from a program or another hub.
// Neither sender has a mailbox here to take a returned message.
// Such mail therefore stays under the orch's name until a strand of that name is listed.
func (s *Store) waitsForHubOrch(msg *Message) bool {
	if msg.Status != StatusUnread || len(msg.Path) != 0 || !s.isHubOrchName(msg.Holder) {
		return false
	}
	return msg.SendingHub != "" || (agentname.IsProgram(msg.From) && !isExternalName(msg.From))
}

// isOpenQuestionOfThisHub reports whether msg is an open question sent by a strand of this hub.
// The sweep must never settle a question from another hub or machine: this hub's strand listing never holds its sender.
func isOpenQuestionOfThisHub(msg *Message) bool {
	return isOpenQuestion(msg) && isStrandName(msg.From) && msg.SendingHub == "" && msg.SendingMachine == ""
}

// sweepSubjects returns the strands that hold unread mail, a chaseable message or have an inject queued, in name order.
// It also returns each strand that sent a question still open.
// Unforwarded unread mail to an orch of this hub from a program or another hub counts for no strand.
// It waits for the orch's strand and is never returned.
func (s *Store) sweepSubjects() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for _, msg := range s.state.messages {
		if (msg.Status == StatusUnread && isStrandName(msg.Holder) && !s.waitsForHubOrch(msg)) || isChaseable(msg) {
			seen[msg.Holder] = true
		}
		if isOpenQuestionOfThisHub(msg) {
			seen[msg.From] = true
		}
	}
	for _, entry := range s.state.injects {
		if entry.Outcome == injectQueued {
			seen[entry.Receiver] = true
		}
	}
	holders := make([]string, 0, len(seen))
	for holder := range seen {
		holders = append(holders, holder)
	}
	sort.Strings(holders)
	return holders
}

// releaseGoneHolder moves what a removed strand held.
// Each unread message goes one step back along its path, to the last forwarder or else the sender.
// It is marked with the receiver that ended unread.
// A message whose step is not a strand, or that another hub sent and no strand here forwarded, is recorded as undelivered.
// A reply wait on it is answered as returned, and so is one on a message that went back to its sender.
// The sender of a question recorded as undelivered is also told in a notice.
// Unread mail from a program or another hub to a hub orch that no strand forwarded is not returned;
// it stays for the orch's strand.
// Each message the strand read and left unanswered while it expected a reply is settled unanswered, with no chase sent.
// Each open question the strand itself sent is settled unanswered too, so a later strand of the same name inherits none.
// Each inject queued for the strand expires.
func (s *Store) releaseGoneHolder(holder string) error {
	listing := s.listStrands()
	return s.do(func() error {
		var ids []int64
		for id, msg := range s.state.messages {
			if msg.Holder == holder && msg.Status == StatusUnread && !s.waitsForHubOrch(msg) {
				ids = append(ids, id)
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			msg := s.state.messages[id]
			next := msg.From
			if n := len(msg.Path); n > 0 {
				next = msg.Path[n-1]
			}
			if !isStrandName(next) || (len(msg.Path) == 0 && msg.SendingHub != "") {
				if err := s.writer.append(record{Event: eventUndelivered, ID: id}); err != nil {
					return err
				}
				s.answerLocked(waitKey{kind: waitReply, id: id}, Outcome{Kind: OutcomeReturned, Message: *s.state.messages[id]})
				if msg.ExpectReply && !msg.Replied && msg.Unanswered == "" {
					if err := s.noticeEndLocked(msg, "ended undelivered: its holder is gone and never read it", listing); err != nil {
						logger.Warn("creel sweep: could not post the notice of an undelivered question", "id", id, "sender", msg.From, "error", err)
					}
				}
				continue
			}
			if err := s.writer.append(record{Event: eventReturned, ID: id, To: next, Receiver: holder}); err != nil {
				return err
			}
			if next == msg.From {
				s.answerLocked(waitKey{kind: waitReply, id: id}, Outcome{Kind: OutcomeReturned, Message: *msg})
			}
			if err := s.deliverMailLocked(id, next); err != nil {
				return err
			}
		}
		for _, msg := range s.chaseableLocked(holder) {
			if err := s.settleUnansweredLocked(msg.ID, UnansweredHolderGone, listing); err != nil {
				return err
			}
		}
		var askedIDs []int64
		for id, msg := range s.state.messages {
			if msg.From == holder && isOpenQuestionOfThisHub(msg) {
				askedIDs = append(askedIDs, id)
			}
		}
		sort.Slice(askedIDs, func(i, j int) bool { return askedIDs[i] < askedIDs[j] })
		for _, id := range askedIDs {
			if err := s.settleUnansweredLocked(id, UnansweredAskerGone, listing); err != nil {
				return err
			}
		}
		for _, entry := range s.queuedEntriesLocked(holder) {
			if err := s.settleInjectLocked(entry.ID, eventExpired); err != nil {
				return err
			}
		}
		return nil
	})
}
