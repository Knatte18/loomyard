// outbound.go implements the sending half's delivery of mail across hubs.
// It delivers each outbound message to its receiving hub, retrying until it is settled.
// A message still undelivered an hour after it was posted is returned.

package creelengine

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// outboundRetryBase is the wait before the second delivery attempt.
	// outboundRetryCeiling caps the waits.
	outboundRetryBase    = time.Second
	outboundRetryCeiling = time.Minute
	// outboundDeadline is how long an outbound message is tried, counted from its journaled post time.
	outboundDeadline = time.Hour
	// outboundCallTimeout bounds one deliver call to another hub, on the clock of the sending side.
	outboundCallTimeout = 30 * time.Second
	// maxHubStarts caps how many times the sending side starts one hub without it answering a call.
	maxHubStarts = 3
	// returnReasonMaxBytes bounds the text of another hub's answer kept as a returned message's reason.
	returnReasonMaxBytes = 200
)

// Codes this package writes itself as the reason a message came back undelivered.
const (
	codeConnectFailed = "connect-failed"
	codeTimeout       = "timeout"
	codeHubUnreadable = "hub-unreadable"
	codeStartCapped   = "start-capped"
	codeBadAnswer     = "bad-answer"
)

// deliverOutcome is the result of one delivery attempt, built from the receiving hub's answer.
type deliverOutcome struct {
	// delivery is accepted or refused, and empty for an answer that is retried.
	delivery string
	// remoteID is the id the receiving hub gave an accepted message.
	remoteID int64
	// reason is why a refused or retried delivery did not go through:
	// one of this package's codes, or the other hub's text, quoted.
	reason string
	// waits is why an accepted message waits undelivered on the receiving hub, empty when that hub named nothing.
	waits WaitReason
}

// quoteAnswer returns the text of another hub's answer as one double-quoted string, so that it reads only as data.
// Control characters, line breaks included, become spaces.
// The text is cut to at most returnReasonMaxBytes bytes, on a whole character.
// Quote marks and backslashes in the result are escaped.
func quoteAnswer(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	if len(text) > returnReasonMaxBytes {
		cut := returnReasonMaxBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// SetOutboundHook sets the function called with a receiving hub's shortname.
// The hook is called whenever an outbound message to that hub is queued.
// It runs after the verb has released the store's mutex, so it may call back into the store.
func (s *Store) SetOutboundHook(hook func(shortname string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.outboundHook = hook
}

// wakeOutboundLocked signals that an outbound message to the hub shortname is queued.
func (s *Store) wakeOutboundLocked(shortname string) {
	s.outboundWakes = append(s.outboundWakes, shortname)
}

// hubDirectory returns the directory of the other hubs, or nil when this engine serves no other hub.
func (s *Store) hubDirectory() HubDirectory {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hubs
}

// pendingOutbound returns the outbound messages to the hub shortname that are not yet settled, oldest first.
func (s *Store) pendingOutbound(shortname string) []outboundEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	var pending []outboundEntry
	for _, entry := range s.state.outbound {
		if entry.ReceivingHub != "" && entry.State == outboundPending && hubOf(entry.To) == shortname {
			pending = append(pending, *entry)
		}
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].ID < pending[j].ID })
	return pending
}

// outboundHubs returns the shortnames of the hubs with an unsettled outbound message, in order.
func (s *Store) outboundHubs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	var hubs []string
	for _, entry := range s.state.outbound {
		if entry.ReceivingHub == "" || entry.State != outboundPending {
			continue
		}
		if shortname := hubOf(entry.To); !seen[shortname] {
			seen[shortname] = true
			hubs = append(hubs, shortname)
		}
	}
	sort.Strings(hubs)
	return hubs
}

// settleDelivered journals that the receiving hub accepted the outbound message id and gave it remoteID.
// waits is why the message waits undelivered there, and its sender is told when it is not empty.
// It does nothing for a message that is no longer pending.
func (s *Store) settleDelivered(id, remoteID int64, waits WaitReason) error {
	var listing strandListing
	if waits != "" {
		listing = s.listStrands()
	}
	return s.do(func() error {
		sent := s.state.outbound[id]
		if sent == nil || sent.State != outboundPending {
			return nil
		}
		if err := s.writer.append(record{Event: eventRemoteDelivered, ID: id, RemoteID: remoteID, Reason: string(waits)}); err != nil {
			return err
		}
		s.tellWaitingLocked(sent, waits, listing)
		return nil
	})
}

// settleReturned journals that the outbound message id came back undelivered for reason.
// It also answers the waits on the message's reply and delivery and posts its sender a notice.
// A sender that is no longer a strand gets no notice.
// A notice that cannot be posted is only logged.
// The return is not undone.
// It does nothing for a message that is no longer pending.
func (s *Store) settleReturned(id int64, reason string) error {
	listing := s.listStrands()
	return s.do(func() error {
		sent := s.state.outbound[id]
		if sent == nil || sent.State != outboundPending {
			return nil
		}
		if err := s.writer.append(record{Event: eventOutboundReturned, ID: id, Reason: reason}); err != nil {
			return err
		}
		for _, kind := range []waitKind{waitReply, waitDelivery} {
			s.answerLocked(waitKey{kind: kind, id: id}, Outcome{Kind: OutcomeReturned, Message: sent.message()})
		}
		if err := s.noticeReturnedLocked(sent.ID, sent.From, sent.To, "", reason, listing); err != nil {
			logger.Warn("creel outbound: could not post the notice of a returned message", "id", id, "sender", sent.From, "error", err)
		}
		return nil
	})
}

// noticeReturnedLocked posts the sender of the message id a notice naming the receiver to and the reason it came back.
// receivingMachine is the machine of a message to another machine, and empty for a message inside one machine.
// The notice of a message to another machine also names the step that clears the reason.
func (s *Store) noticeReturnedLocked(id int64, from, to, receivingMachine, reason string, listing strandListing) error {
	body := fmt.Sprintf("Message #%d to %s came back undelivered, reason: %s; way forward: lym creel log --id %d shows its path, then post it again or decide without the answer", id, to, reason, id)
	if receivingMachine != "" {
		body = fmt.Sprintf("Message #%d to %s came back undelivered, reason: %s; way forward: %s, then post it again or decide without the answer; lym creel log --id %d shows its path",
			id, to, reason, machineHoldWayForward(reason, receivingMachine), id)
	}
	return s.postNoticeLocked(record{To: from, Body: body}, listing)
}

// postNoticeLocked posts notice, which carries a receiver and a body, if the listing shows the receiver as a strand.
// A listing that failed is returned as its error.
// A receiver that is no longer a strand gets no notice.
func (s *Store) postNoticeLocked(notice record, listing strandListing) error {
	if listing.err != nil {
		return listing.err
	}
	if _, listed := findStrand(listing.strands, notice.To); !listed {
		return nil
	}
	sender, err := s.chaserSender()
	if err != nil {
		return err
	}
	notice.Kind = kindMail
	id, err := s.appendPostedLocked(sender, notice)
	if err != nil {
		return err
	}
	return s.deliverMailLocked(id, notice.To)
}

// wakeOutbound starts the worker of the hub shortname when the hub has a pending outbound message and no worker runs.
// A running worker is left alone.
// A wake never hastens its retry.
// Without a directory of the other hubs, no worker starts.
func (s *Scheduler) wakeOutbound(shortname string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || s.store.hubDirectory() == nil || s.outbound[shortname] != nil {
		return
	}
	if len(s.store.pendingOutbound(shortname)) == 0 {
		return
	}
	started := &outboundWorker{scheduler: s, shortname: shortname}
	s.outbound[shortname] = started
	s.wg.Add(1)
	go started.run()
}

// countHubStart counts one successful start of the daemon of the hub shortname.
func (s *Scheduler) countHubStart(shortname string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hubStarts[shortname]++
}

// hubStartsCapped reports whether the daemon of the hub shortname was started too often:
// maxHubStarts times without answering a call since.
func (s *Scheduler) hubStartsCapped(shortname string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hubStarts[shortname] >= maxHubStarts
}

// hubAnswered resets the start count and the cap warning of the hub shortname, because it has answered a call.
func (s *Scheduler) hubAnswered(shortname string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.hubStarts, shortname)
	delete(s.hubCapWarned, shortname)
}

// firstCapWarning reports whether this is the first cap warning for the hub shortname in the current episode.
func (s *Scheduler) firstCapWarning(shortname string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hubCapWarned[shortname] {
		return false
	}
	s.hubCapWarned[shortname] = true
	return true
}

// outboundWorker delivers the outbound messages to one receiving hub, one at a time, oldest first.
type outboundWorker struct {
	scheduler *Scheduler
	// shortname names the receiving hub, whose folder may change between two attempts.
	shortname string
	// journalWarned is true from the warning for a failed journal write until a journal write succeeds.
	journalWarned bool
}

// run delivers the pending messages of its hub, oldest first, until none is pending or a shutdown begins.
// A message the hub accepts is marked delivered.
// A message the hub refuses, or that is still undelivered at its deadline, is returned with its last answer as the reason.
// Any other message is tried again.
func (w *outboundWorker) run() {
	defer w.scheduler.wg.Done()
	store, clock := w.scheduler.store, w.scheduler.clock
	var (
		current int64
		wait    time.Duration
	)
	for {
		select {
		case <-w.scheduler.stop:
			return
		default:
		}
		pending := store.pendingOutbound(w.shortname)
		if len(pending) == 0 {
			if w.retire() {
				return
			}
			continue
		}
		entry := pending[0]
		if entry.ID != current {
			current, wait = entry.ID, outboundRetryBase
		}
		if w.conclude(entry, w.attempt(entry)) {
			continue
		}
		remaining := entry.Posted.Add(outboundDeadline).Sub(clock.Now())
		next := min(wait, max(remaining, outboundRetryBase))
		wait = min(wait*2, outboundRetryCeiling)
		select {
		case <-clock.After(next):
		case <-w.scheduler.stop:
			return
		}
	}
}

// retire removes the worker once nothing is pending, or once a shutdown is under way.
// It reports false when something arrived meanwhile and no shutdown is under way.
// In that case the worker carries on.
func (w *outboundWorker) retire() bool {
	s := w.scheduler
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.store.pendingOutbound(w.shortname)) > 0 && !s.stopping {
		return false
	}
	delete(s.outbound, w.shortname)
	return true
}

// conclude journals what answer decides for entry and reports whether the entry is settled.
// A failed journal write leaves the entry pending.
// The failure is logged once per episode.
func (w *outboundWorker) conclude(entry outboundEntry, answer deliverOutcome) bool {
	store := w.scheduler.store
	var err error
	switch {
	case answer.delivery == deliveryAccepted:
		err = store.settleDelivered(entry.ID, answer.remoteID, answer.waits)
	case answer.delivery == deliveryRefused, !w.scheduler.clock.Now().Before(entry.Posted.Add(outboundDeadline)):
		err = store.settleReturned(entry.ID, answer.reason)
	default:
		return false
	}
	if err != nil {
		if !w.journalWarned {
			w.journalWarned = true
			logger.Warn("creel outbound: could not journal the settling of a message to another hub, so it is tried again", "id", entry.ID, "hub", w.shortname, "error", err)
		}
		return false
	}
	w.journalWarned = false
	return true
}

// attempt makes one deliver call for entry to the hub that receives it, and returns the outcome of the answer.
// If no answer comes, the call may start that hub, up to maxHubStarts times.
// The caller must not hold the store lock, since attempt takes it itself.
func (w *outboundWorker) attempt(entry outboundEntry) (answer deliverOutcome) {
	scheduler := w.scheduler
	hubs := scheduler.store.hubDirectory()
	geometry, err := presentGeometry(hubs, w.shortname)
	if err != nil {
		return deliverOutcome{reason: codeHubUnreadable}
	}
	capped := scheduler.hubStartsCapped(w.shortname)
	spawnFailed := false
	var spawn func() (Spawn, error)
	if !capped {
		spawn = func() (Spawn, error) {
			started, err := hubs.Spawn(geometry.HubPath, geometry.DaemonLogPath)
			spawnFailed = err != nil
			if err == nil {
				scheduler.countHubStart(w.shortname)
			}
			return started, err
		}
	}
	mail := HubMail{
		SendingID: entry.ID, Sender: entry.From, Receiver: entry.To, ReplyTo: entry.ReplyTo,
		ExpectReply: entry.ExpectReply, Posted: entry.Posted, Body: entry.Body, DeliveredTo: entry.DeliveredTo,
	}
	resp, err := NewClient(geometry, Claim{}, spawn, scheduler.clock).Call(Request{Verb: VerbDeliver, Mail: &mail}, outboundCallTimeout, nil)
	var (
		refusal *daemonRefusal
		lost    *connLostError
	)
	switch {
	case errors.As(err, &refusal):
		scheduler.hubAnswered(w.shortname)
		return deliverOutcome{reason: quoteAnswer(refusal.Error())}
	case errors.Is(err, ErrWaitTimeout):
		return deliverOutcome{reason: codeTimeout}
	case spawnFailed:
		return deliverOutcome{reason: codeConnectFailed}
	case errors.As(err, &lost):
		if capped {
			if scheduler.firstCapWarning(w.shortname) {
				logger.Warn("creel outbound: the daemon of another hub was started too often without answering, so it is not started again until it answers; see its daemon log", "hub", w.shortname, "daemon_log", geometry.DaemonLogPath)
			}
			return deliverOutcome{reason: codeStartCapped}
		}
		return deliverOutcome{reason: codeConnectFailed}
	case err != nil:
		return deliverOutcome{reason: codeBadAnswer}
	}
	scheduler.hubAnswered(w.shortname)
	switch resp.Delivery {
	case deliveryAccepted:
		return deliverOutcome{delivery: deliveryAccepted, remoteID: resp.ID, waits: parseWaitReason(string(resp.WaitReason))}
	case deliveryRefused:
		return deliverOutcome{delivery: deliveryRefused, reason: quoteAnswer(resp.Reason)}
	}
	return deliverOutcome{reason: codeBadAnswer}
}
