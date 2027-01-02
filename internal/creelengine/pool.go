// pool.go holds the Store, the folded pool of one hub with its journal writer, clock, waiter registry and wake hook.

package creelengine

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubevents"
)

const (
	// maxBodyBytes caps the body of a reply to EXTERNAL.
	maxBodyBytes = 64 << 10
	// defaultInjectTTL is how long an inject lives when its sender names no TTL.
	defaultInjectTTL = 10 * time.Minute
	// maxInjectTTL is the longest TTL an inject may carry.
	maxInjectTTL = time.Hour
	// maxHoldDuration is the longest a hold may last.
	maxHoldDuration = time.Hour
)

// Store is the pool of one hub: the state recorded in its journal.
// Every mutating verb is journaled and synced before it changes the pool or answers.
// A Store is safe for concurrent use.
type Store struct {
	mu       sync.Mutex
	geom     Geometry
	delivery Delivery
	clock    Clock
	state    *pool
	writer   *journalWriter
	// reserved maps a message id to the holder whose read is handing it out and has not yet been acked.
	reserved map[int64]string
	waiters  map[waitKey][]*Waiter
	wakeHook func(receiver string)
	wakes    []string
	// mailSeq counts the posts, replies, returns and injects that put something new in the pool.
	mailSeq uint64
	// agedWritten maps an inject id to the consumed seconds its last aged event recorded.
	agedWritten map[int64]int64
	// stalls maps a receiver to its standing stall: the clock time it began and the clock time a probe last read it.
	stalls map[string]stallNote
	// paneLocks maps a receiver to the mutex that serialises an interrupt of its pane with its deliveries.
	paneLocks map[string]*sync.Mutex
	// flags holds the file names of the flags the flag directory holds, as this store last set or found them.
	flags map[string]bool
	// stopBlocks maps a strand to its Stop claims that handed out mail this turn, not journaled.
	// No entry means at the cap.
	stopBlocks map[string]int
	// wakeMarks maps a hook strand to its last ring: its claimable and bell sets, clock time and answer; memory only.
	wakeMarks map[string]wakeMark
	// echoes maps a strand to the ring mail its operator is owed, oldest first.
	// It lives in memory only, so a restart drops it.
	echoes map[string][]echoItem
	// opened is the clock time the store opened.
	// A strand whose hook waiter never registered counts its grace from it.
	opened time.Time
	// waiterEnds maps a hook strand to the clock time its last hook waiter ended.
	waiterEnds map[string]time.Time
	// chaseWritten maps a message id to the whole seconds of its chase clock its last chase-aged record recorded.
	chaseWritten map[int64]int64
	// chaseBase maps a message id whose chase step was due at opening to the clock then.
	// That clock time is the base its next step counts from.
	chaseBase map[int64]time.Duration
	// hubs reaches the other hubs of the machine, nil when none is served.
	// goos is the platform the store runs on.
	hubs HubDirectory
	goos string
	// dropWindows maps the path of a sending hub to its window of drop notices.
	// It is kept in memory alone.
	dropWindows map[string]*dropWindow
	// outboundHook takes a hub's shortname when a message to that hub is queued.
	// outboundWakes holds shortnames until it runs.
	outboundHook  func(shortname string)
	outboundWakes []string
	// bridge tells the store this machine's names and whether an orch may post to another machine.
	// It also takes word of each message journaled for another machine.
	// It is nil when the store runs without a machine bridge.
	bridge MachineBridge
	// machineHook is called when a message to another machine was journaled.
	// machineWake holds that signal until it runs.
	machineHook func()
	machineWake bool
	// recordEvent receives a hub event draft for each post stored to the Slack relay program.
	// A nil recordEvent records nothing.
	recordEvent func(hubevents.Draft)
	// fallbackAfter is how long a program may leave mail that carries a fallback untended before the sweep moves it.
	// Zero moves none.
	fallbackAfter time.Duration
}

// paneLock returns the one mutex of receiver's pane.
// An interrupt holds it while the interrupt runs,
// and a worker holds it from before it asks whether the pane is idle until its send or reminder ends.
func (s *Store) paneLock(receiver string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock := s.paneLocks[receiver]
	if lock == nil {
		lock = &sync.Mutex{}
		s.paneLocks[receiver] = lock
	}
	return lock
}

// stallNote is the stall standing for a receiver.
// at is when the stall began, the time every note and answer prints,
// and readAt is when a probe last read it.
type stallNote struct {
	stall  Stall
	at     time.Time
	readAt time.Time
}

// stallFreshness is how old a stall's last reading may be and still reach a waiter or an expired answer.
// A probe that reads runs at least every probeBackoffCeiling.
// Only a stall that no probe has read for twice that long is withheld.
const stallFreshness = 2 * probeBackoffCeiling

// freshStallLocked returns receiver's standing stall when a probe read it no longer ago than stallFreshness.
// Otherwise it returns no stall.
// A stale stall is dropped, so its next reading journals a new stalled record.
func (s *Store) freshStallLocked(receiver string) (stallNote, bool) {
	note, ok := s.stalls[receiver]
	if !ok {
		return stallNote{}, false
	}
	if s.clock.Now().Sub(note.readAt) > stallFreshness {
		delete(s.stalls, receiver)
		return stallNote{}, false
	}
	return note, true
}

// OpenStore returns the store for the journal under geom.JournalDir, with the journal open for appending.
func OpenStore(geom Geometry, delivery Delivery, clock Clock) (*Store, error) {
	state, err := foldJournal(geom.JournalDir)
	if err != nil {
		return nil, err
	}
	writer, err := openJournal(geom.JournalDir, clock, state)
	if err != nil {
		return nil, err
	}
	store := &Store{
		geom: geom, delivery: delivery, clock: clock, state: state, writer: writer,
		reserved: map[int64]string{}, waiters: map[waitKey][]*Waiter{}, agedWritten: map[int64]int64{},
		stalls: map[string]stallNote{}, paneLocks: map[string]*sync.Mutex{}, flags: map[string]bool{}, stopBlocks: map[string]int{}, wakeMarks: map[string]wakeMark{},
		echoes: map[string][]echoItem{}, opened: clock.Now(), waiterEnds: map[string]time.Time{},
		chaseWritten: map[int64]int64{}, chaseBase: map[int64]time.Duration{}, dropWindows: map[string]*dropWindow{},
	}
	store.seedChaseClock()
	if err := store.repairChases(); err != nil {
		_ = writer.close()
		return nil, err
	}
	return store, nil
}

// Close closes the journal's open day file.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writer.close()
}

// RollDay opens the journal's file for the clock's UTC day when that day has changed.
// A clock that stepped back a day opens no older file.
// The roll also carries live state out of the files past retention.
func (s *Store) RollDay() error {
	return s.do(func() error { return s.writer.rollTo(s.clock.Now().UTC()) })
}

// SetWakeHook sets the function called with a receiver name when that receiver has something to deliver.
// Mail, an inject or a release can make a receiver worth a delivery attempt.
// The hook runs after the verb has released the store's mutex, so it may call back into the store.
func (s *Store) SetWakeHook(hook func(receiver string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wakeHook = hook
}

// do runs fn under the store's mutex and returns the error fn returns.
// When fn journaled a record, the strands' mail flags follow the pool before the mutex is freed,
// even when fn failed after it journaled.
// Each receiver fn signalled gets one wake hook call.
// Each hub fn queued a message to gets one outbound hook call.
// When fn journaled a message to another machine, the machine hook is called once and the machine bridge is told once.
// The hooks run once the mutex is freed, so they may call back into the store.
func (s *Store) do(fn func() error) error {
	s.mu.Lock()
	appended := s.writer.appended
	err := fn()
	if s.writer.appended != appended {
		s.syncFlagsLocked()
	}
	wakes, hook := s.wakes, s.wakeHook
	outboundWakes, outboundHook := s.outboundWakes, s.outboundHook
	machineWake, machineHook, bridge := s.machineWake, s.machineHook, s.bridge
	s.wakes, s.outboundWakes, s.machineWake = nil, nil, false
	s.mu.Unlock()
	if hook != nil {
		seen := map[string]bool{}
		for _, receiver := range wakes {
			if !seen[receiver] {
				seen[receiver] = true
				hook(receiver)
			}
		}
	}
	if outboundHook != nil {
		seen := map[string]bool{}
		for _, shortname := range outboundWakes {
			if !seen[shortname] {
				seen[shortname] = true
				outboundHook(shortname)
			}
		}
	}
	if machineWake && machineHook != nil {
		machineHook()
	}
	if machineWake {
		bridge.MachineMailPosted()
	}
	return err
}

// wakeLocked signals that receiver has something to deliver.
func (s *Store) wakeLocked(receiver string) {
	s.wakes = append(s.wakes, receiver)
}

// readStrands lists the hub's strands.
func (s *Store) readStrands() ([]Strand, error) {
	strands, err := s.delivery.Strands()
	if err != nil {
		return nil, fmt.Errorf("creel: could not read the hub's strands: %w", err)
	}
	return strands, nil
}

// findStrand returns the strand with the given name.
func findStrand(strands []Strand, name string) (Strand, bool) {
	for _, strand := range strands {
		if strand.Name == name {
			return strand, true
		}
	}
	return Strand{}, false
}

// isExternalName reports whether full is a hub's EXTERNAL sender name.
func isExternalName(full string) bool {
	_, name, err := agentname.ParseProgram(full)
	return err == nil && name == agentname.External
}

// isHubOrchName reports whether full is the fixed name of an orch of this hub.
// That name is `<shortname>:orch` for the prime's orch and `<shortname>:<slug>:orch` for a beam's.
func (s *Store) isHubOrchName(full string) bool {
	name, err := agentname.Parse(full)
	return err == nil && name.Shortname == s.geom.Shortname && name.Role == agentname.RoleOrch
}

// checkReceiverLocked returns nil when name may receive mail.
// A receiver is a strand, a program that has posted or read, or the fixed name of an orch of this hub.
// EXTERNAL is never one.
func (s *Store) checkReceiverLocked(strands []Strand, name string) error {
	if isExternalName(name) {
		return fmt.Errorf("creel: %s is never a receiver: it has no address; an external sender waits for its answer with `lym creel post --wait-reply`, and a reply reaches it with `--reply`", name)
	}
	if _, ok := findStrand(strands, name); ok || s.state.programs[name] || s.isHubOrchName(name) {
		return nil
	}
	known := make([]string, 0, len(strands)+len(s.state.programs))
	for _, strand := range strands {
		known = append(known, strand.Name)
	}
	for program := range s.state.programs {
		known = append(known, program)
	}
	sort.Strings(known)
	listing := "none"
	if len(known) > 0 {
		listing = strings.Join(known, ", ")
	}
	return fmt.Errorf("creel: unknown receiver %q; the names that exist: %s", name, listing)
}

// liveHoldLocked returns the hold on receiver that has not expired, or nil.
func (s *Store) liveHoldLocked(receiver string) *holdEntry {
	hold := s.state.holds[receiver]
	if hold == nil || !hold.Expires.After(s.clock.Now()) {
		return nil
	}
	return hold
}

// OutcomeKind names how a waited-on thing settled.
type OutcomeKind string

// The outcomes a Waiter receives.
const (
	// OutcomeReply is a reply handed over to an EXTERNAL sender's waiting post.
	OutcomeReply OutcomeKind = "reply"
	// OutcomeReturned is a message that returned undelivered.
	OutcomeReturned OutcomeKind = "returned"
	// OutcomeInjected, OutcomeUnconfirmed and OutcomeExpired are the three ends of an inject.
	OutcomeInjected    OutcomeKind = "injected"
	OutcomeUnconfirmed OutcomeKind = "unconfirmed"
	OutcomeExpired     OutcomeKind = "expired"
	// OutcomeUnanswered is a marked message its holder read and never answered.
	OutcomeUnanswered OutcomeKind = "unanswered"
	// OutcomeMail means the waited-on holder now holds unread mail.
	OutcomeMail OutcomeKind = "mail"
	// OutcomeRing means the waiter's idle strand was woken.
	// A ring to a waiter marked as taking mail carries the claimed mail in Outcome.Reading.
	// A ring to an unmarked waiter carries none.
	OutcomeRing OutcomeKind = "ring"
	// OutcomeSuperseded means a newer waiter of the same strand replaced this one.
	OutcomeSuperseded OutcomeKind = "superseded"
	// OutcomeStored means the receiving hub stored a message to another hub.
	OutcomeStored OutcomeKind = "stored"
)

// Outcome is the answer to a wait.
// Message is the reply or the returned message, and zero for the others.
// Stall and StallAt are the receiver's fresh stall and the time it began, when an inject expired.
// Both are empty and zero when no stall stood.
// Reading is the claim a ring to a marked waiter carries,
// and it stays reserved until it is acknowledged or released.
// Reading is nil for every other outcome.
// Warning says why a message another hub stored waits there undelivered, and is empty when nothing known keeps it back.
type Outcome struct {
	Kind    OutcomeKind
	Message Message
	Stall   Stall
	StallAt time.Time
	Reading *Reading
	Warning string
}

// StallNote is what a waiter hears before its outcome.
// For a wait on an inject it is a stall a probe read for the receiver and the time the stall began.
// For a wait on a reply it is a Warning that the message waits undelivered on another hub.
type StallNote struct {
	Stall   Stall
	At      time.Time
	Warning string
}

// waitKind is the kind of wait a waitKey names.
type waitKind int

const (
	waitReply waitKind = iota
	waitInject
	waitHolder
	waitHook     waitKind = 3
	waitDelivery waitKind = 4
)

// waitKey names what a waiter waits on:
// the reply to a message id, an inject id, mail for a holder, the ring of a strand's idle waiter,
// or the receiving hub's answer to a message id.
type waitKey struct {
	kind   waitKind
	id     int64
	holder string
	// from narrows a wait for mail to one sender, empty for every sender.
	from string
}

// Waiter is one registered wait.
// Its channel receives the outcome once,
// and the wait ends there.
type Waiter struct {
	// C receives the outcome.
	C <-chan Outcome
	// Progress receives the stall of the inject's receiver each time it changes,
	// and each warning that a message whose reply is waited on waits undelivered on another hub.
	// Only a wait on an inject or a reply has one.
	// A newer note replaces an unread older one.
	Progress <-chan StallNote
	ch       chan Outcome
	progress chan StallNote
	store    *Store
	key      waitKey
	// told is the stall the waiter was last told, empty when none.
	// A reading that differs from it is notified.
	told Stall
	// takesMail marks an idle waiter whose ring carries the strand's claimed mail;
	// it is set under the store's mutex when the waiter registers.
	takesMail bool
}

// notify hands note to the waiter's progress channel, replacing a note nobody has read.
// Call it only under the store's mutex: it is the channel's only sender, so the slot is free after a drain.
func (w *Waiter) notify(note StallNote) {
	for {
		select {
		case w.progress <- note:
			return
		default:
		}
		select {
		case <-w.progress:
		default:
		}
	}
}

// Cancel unregisters the wait; a waiter already answered is unaffected.
// A hook waiter's end, answered or not, is recorded at the clock time, from which its strand's bell grace runs.
// A hook waiter's ring outcome still unread in its channel is drained and its claim released,
// so a ring nobody took returns its mail.
// A reply still unread in the channel is put back for the next wait on the message.
func (w *Waiter) Cancel() {
	w.store.mu.Lock()
	if w.key.kind == waitHook {
		w.store.waiterEnds[w.key.holder] = w.store.clock.Now()
	}
	list := w.store.waiters[w.key]
	for i, other := range list {
		if other == w {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(w.store.waiters, w.key)
	} else {
		w.store.waiters[w.key] = list
	}
	w.store.mu.Unlock()
	if w.key.kind != waitHook && w.key.kind != waitReply {
		return
	}
	select {
	case outcome := <-w.ch:
		if outcome.Reading != nil {
			outcome.Reading.Release()
		}
		w.store.putBackReply(outcome)
	default:
	}
}

// addWaiterLocked registers a wait on key, and answers it at once when its outcome already stands in the pool.
// A wait on an inject also gets the receiver's fresh stall as its first progress note.
func (s *Store) addWaiterLocked(key waitKey) (*Waiter, error) {
	ch := make(chan Outcome, 1)
	waiter := &Waiter{C: ch, ch: ch, store: s, key: key}
	if key.kind == waitInject || key.kind == waitReply {
		waiter.progress = make(chan StallNote, 1)
		waiter.Progress = waiter.progress
	}
	outcome, settled, err := s.settledOutcomeLocked(key)
	if err != nil {
		return nil, err
	}
	if settled {
		ch <- outcome
		return waiter, nil
	}
	if key.kind == waitInject {
		if entry := s.state.injects[key.id]; entry != nil {
			if note, ok := s.freshStallLocked(entry.Receiver); ok {
				waiter.notify(StallNote{Stall: note.stall, At: note.at})
				waiter.told = note.stall
			}
		}
	}
	s.waiters[key] = append(s.waiters[key], waiter)
	return waiter, nil
}

// answerLocked answers every waiter on key with outcome and reports how many there were.
func (s *Store) answerLocked(key waitKey, outcome Outcome) int {
	list := s.waiters[key]
	delete(s.waiters, key)
	for _, waiter := range list {
		waiter.ch <- outcome
	}
	return len(list)
}

// answerMailWaitsLocked answers each wait for holder's mail that the mail holder now holds satisfies.
func (s *Store) answerMailWaitsLocked(holder string) {
	for key := range s.waiters {
		if key.kind == waitHolder && key.holder == holder && len(s.unreadLocked(holder, key.from)) > 0 {
			s.answerLocked(key, Outcome{Kind: OutcomeMail})
		}
	}
}

// oldestReplyLocked returns the first reply the pool holds to message id, or nil when it holds none.
func (s *Store) oldestReplyLocked(id int64) *Message {
	var oldest *Message
	for _, msg := range s.state.messages {
		if msg.Kind == kindReply && msg.ReplyTo == id && (oldest == nil || msg.ID < oldest.ID) {
			oldest = msg
		}
	}
	return oldest
}

// settledOutcomeLocked reports an outcome that already stands in the pool for key.
// A reply to an EXTERNAL sender that is not marked delivered is handed over and marked delivered.
// A reply to any other sender is handed over without being marked delivered.
// A message its own sender holds counts as returned, since nobody else is left to answer it.
func (s *Store) settledOutcomeLocked(key waitKey) (Outcome, bool, error) {
	switch key.kind {
	case waitReply:
		if sent := s.state.outbound[key.id]; sent != nil {
			oldest := s.oldestReplyLocked(key.id)
			switch {
			case oldest != nil:
				return Outcome{Kind: OutcomeReply, Message: *oldest}, true, nil
			case sent.State == outboundReturned:
				return Outcome{Kind: OutcomeReturned, Message: sent.message()}, true, nil
			case sent.RemoteEnd != "":
				return sent.remoteEndOutcome(), true, nil
			}
			return Outcome{}, false, nil
		}
		var replies []*Message
		for _, msg := range s.state.messages {
			if msg.Kind == kindReply && msg.ReplyTo == key.id && msg.Status != StatusDelivered && isExternalName(msg.Holder) {
				replies = append(replies, msg)
			}
		}
		if len(replies) > 0 {
			sort.Slice(replies, func(i, j int) bool { return replies[i].ID < replies[j].ID })
			reply := replies[0]
			if err := s.writer.append(record{Event: eventDelivered, ID: reply.ID}); err != nil {
				return Outcome{}, false, err
			}
			return Outcome{Kind: OutcomeReply, Message: *reply}, true, nil
		}
		if original := s.state.messages[key.id]; original != nil && !isExternalName(original.From) {
			// A reply to a strand's or program's message stays mail to it, so no delivered record is journaled.
			if oldest := s.oldestReplyLocked(key.id); oldest != nil {
				return Outcome{Kind: OutcomeReply, Message: *oldest}, true, nil
			}
		}
		if msg := s.state.messages[key.id]; msg != nil && msg.Unanswered != "" {
			return Outcome{Kind: OutcomeUnanswered, Message: *msg}, true, nil
		}
		if msg := s.state.messages[key.id]; msg != nil && (msg.Status == StatusUndelivered || msg.Holder == msg.From) {
			return Outcome{Kind: OutcomeReturned, Message: *msg}, true, nil
		}
	case waitInject:
		if entry := s.state.injects[key.id]; entry != nil {
			switch entry.Outcome {
			case injectInjected:
				return Outcome{Kind: OutcomeInjected}, true, nil
			case injectUnconfirmed:
				return Outcome{Kind: OutcomeUnconfirmed}, true, nil
			case injectExpired:
				return Outcome{Kind: OutcomeExpired}, true, nil
			}
		}
	case waitHolder:
		if len(s.unreadLocked(key.holder, key.from)) > 0 {
			return Outcome{Kind: OutcomeMail}, true, nil
		}
	}
	return Outcome{}, false, nil
}

// unreadLocked returns the unread messages holder holds and no read is handing out, oldest first.
// A non-empty from narrows the result to messages from that sender.
func (s *Store) unreadLocked(holder, from string) []*Message {
	var unread []*Message
	for id, msg := range s.state.messages {
		if msg.Holder == holder && msg.Status == StatusUnread && s.reserved[id] == "" && (from == "" || msg.From == from) {
			unread = append(unread, msg)
		}
	}
	sort.Slice(unread, func(i, j int) bool { return unread[i].ID < unread[j].ID })
	return unread
}

// wakeMark is the record of a hook strand's last ring and bell.
// ids are the claimable message ids the ring was for, and at is the clock time of the ring.
// answered becomes true when the ring's own claim is acknowledged or a claim hands out mail,
// or when a read after the ring finds a turn in progress.
// at and answered stay until the next ring replaces them, whatever the claimable set does meanwhile.
// bellIDs are the claimable ids the typed bell was for, empty when none was typed.
// A claimable set that differs from bellIDs had no typed bell.
type wakeMark struct {
	ids      []int64
	at       time.Time
	answered bool
	bellIDs  []int64
}
