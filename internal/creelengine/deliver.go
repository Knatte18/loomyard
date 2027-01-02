// deliver.go runs the Scheduler, which types queued injects, notices and reminders into panes.

package creelengine

import (
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// probeBackoffBase is the wait between a worker's probes at first and after a probe that delivered.
	probeBackoffBase = time.Second
	// probeBackoffCeiling is the longest a worker waits between probes while its probes deliver nothing.
	probeBackoffCeiling = 8 * time.Second
	// agedPersistInterval is how often the TTL an inject has consumed is journaled while it runs.
	agedPersistInterval = time.Minute
	// bellGrace is how long a hook strand with no live waiter waits before it gets the bell.
	// The wait counts from the later of the store's opening and the end of its last waiter.
	// It keeps the bell out of the moment between a Stop and its waiter's connection.
	bellGrace = 5 * time.Second
	// ringAnswerWindow is how long a ring may stand unanswered.
	// The bell follows once the window passes with the ring unanswered, or with the turn it woke lacking a turn end.
	ringAnswerWindow = 30 * time.Second
)

// BellLine is the fixed line typed into an idle hook strand that has mail no waiter reaches.
// It carries no sender text, so no post is typed.
const BellLine = "[creel] Mail is waiting for you. End this turn now; creel hands the mail to you as the turn ends. Do not run lym creel read for it."

// Scheduler delivers what the pool holds into panes.
// At most one delivery is in flight per receiver.
// It types queued injects into every live strand.
// A hook strand, one marked CreelHooks, has its mail rung to its idle waiter.
// A fixed bell line wakes it where no waiter reaches.
// Every other strand is a pane-mail strand, whatever its engine, and gets notices and reminders.
// A program's mailbox is never reminded.
type Scheduler struct {
	store    *Store
	delivery Delivery
	clock    Clock

	mu      sync.Mutex
	workers map[string]*worker
	// chasers holds the one chaser of each holder with a chaseable message.
	chasers  map[string]*chaser
	stopping bool
	stop     chan struct{}
	wg       sync.WaitGroup
	// sweepWake tells the removed-holder sweep that the pool changed.
	sweepWake chan struct{}
	// outbound holds the one worker of each receiving hub's shortname with a pending outbound message.
	outbound map[string]*outboundWorker
	// hubStarts counts starts per hub shortname since its daemon last answered;
	// hubCapWarned marks the shortnames warned this episode.
	hubStarts    map[string]int
	hubCapWarned map[string]bool
	// machineWake tells the machine hour loop that a message to another machine was journaled.
	machineWake chan struct{}
}

// NewScheduler returns a Scheduler delivering the store's pool through delivery.
func NewScheduler(store *Store, delivery Delivery, clock Clock) *Scheduler {
	return &Scheduler{
		store: store, delivery: delivery, clock: clock,
		workers: map[string]*worker{}, chasers: map[string]*chaser{}, stop: make(chan struct{}), sweepWake: make(chan struct{}, 1),
		outbound: map[string]*outboundWorker{}, hubStarts: map[string]int{}, hubCapWarned: map[string]bool{},
		machineWake: make(chan struct{}, 1),
	}
}

// Start begins delivering, chasing and sending what the pool holds, what was pending before the call included,
// and begins sweeping removed holders.
// Every message to another machine already past its hour is returned.
func (s *Scheduler) Start() {
	s.store.SetWakeHook(s.wake)
	s.store.SetOutboundHook(s.wakeOutbound)
	s.store.SetMachineHook(s.wakeMachineHour)
	s.wg.Add(2)
	go s.sweepLoop()
	go s.machineHourLoop()
	for _, receiver := range s.store.pendingReceivers() {
		s.wake(receiver)
	}
	for _, holder := range s.store.chaseSubjects() {
		s.wake(holder)
	}
	for _, shortname := range s.store.outboundHubs() {
		s.wakeOutbound(shortname)
	}
}

// Stop starts no new send and waits for the sends in flight to return and journal their outcomes.
// It persists the TTL each queued inject has consumed and the chase clock each chaser has counted.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return
	}
	s.stopping = true
	close(s.stop)
	s.mu.Unlock()
	s.wg.Wait()
}

// wake tells the scheduler that the pool changed for receiver.
func (s *Scheduler) wake(receiver string) {
	select {
	case s.sweepWake <- struct{}{}:
	default:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return
	}
	s.wakeChaserLocked(receiver)
	if running := s.workers[receiver]; running != nil {
		select {
		case running.wake <- struct{}{}:
		default:
		}
		return
	}
	if !s.store.hasPending(receiver) {
		return
	}
	started := &worker{scheduler: s, receiver: receiver, wake: make(chan struct{}, 1), lastError: map[string]string{}}
	s.workers[receiver] = started
	s.wg.Add(1)
	go started.run()
}

// worker delivers to one receiver.
type worker struct {
	scheduler *Scheduler
	receiver  string
	wake      chan struct{}

	// known says whether a probe has seen the receiver; running says whether it was live and unpaused at the last probe.
	known     bool
	running   bool
	lastProbe time.Time
	lastAged  time.Time
	// lastError holds the last error reported per kind, so a repeated error logs once.
	lastError map[string]string
}

// run delivers to the receiver until nothing is pending for it or the scheduler stops.
func (w *worker) run() {
	defer w.scheduler.wg.Done()
	var lastWait time.Duration
	for {
		select {
		case <-w.scheduler.stop:
			w.finish()
			return
		default:
		}
		delivered, pending := w.probe()
		if !pending {
			if w.retire() {
				return
			}
			continue
		}
		next := probeBackoffBase
		if !delivered && lastWait > 0 {
			next = min(lastWait*2, probeBackoffCeiling)
		}
		lastWait = next
		// Capped so that a queued inject expires when its TTL runs out, not up to a whole backoff later.
		if w.running {
			if remaining, queued := w.scheduler.store.remainingTTL(w.receiver); queued {
				next = min(next, max(remaining, probeBackoffBase))
			}
		}
		select {
		case <-w.wake:
			lastWait = 0
		case <-w.scheduler.clock.After(next):
		case <-w.scheduler.stop:
			w.finish()
			return
		}
	}
}

// retire removes the worker once nothing is pending;
// it reports false when something arrived meanwhile and the worker carries on.
func (w *worker) retire() bool {
	w.scheduler.mu.Lock()
	defer w.scheduler.mu.Unlock()
	if w.scheduler.store.hasPending(w.receiver) && !w.scheduler.stopping {
		return false
	}
	delete(w.scheduler.workers, w.receiver)
	return true
}

// finish counts the TTL consumed since the last probe and persists it.
func (w *worker) finish() {
	store := w.scheduler.store
	if w.known && w.running {
		w.report("journal", store.ageInjects(w.receiver, w.lastProbe, w.scheduler.clock.Now()))
	}
	w.report("journal", store.persistAged(w.receiver))
}

// report logs err once per change of error for kind, and clears the kind when err is nil.
func (w *worker) report(kind string, err error) {
	if err == nil {
		delete(w.lastError, kind)
		return
	}
	if w.lastError[kind] == err.Error() {
		return
	}
	w.lastError[kind] = err.Error()
	logger.Warn("creel delivery: "+kind+" failed", "receiver", w.receiver, "error", err)
}

// probe makes one delivery attempt for the receiver.
// It types a queued inject into any live strand first.
// With none due, it rings a hook strand's idle waiter, or types a notice or the reminder into a pane-mail strand.
// A hook strand is also woken when its queued inject could not be typed.
// Its first result reports whether it typed something or dropped an inject it can never type.
// Its second reports whether the receiver still has deliveries pending.
func (w *worker) probe() (delivered, pending bool) {
	store, clock := w.scheduler.store, w.scheduler.clock
	if !store.hasPending(w.receiver) {
		return false, false
	}
	now := clock.Now()
	if w.known && w.running {
		w.report("journal", store.ageInjects(w.receiver, w.lastProbe, now))
	}
	w.lastProbe = now
	strand, running := w.locate()
	switch {
	case !w.known:
		w.lastAged = now
	case running != w.running, running && now.Sub(w.lastAged) >= agedPersistInterval:
		w.report("journal", store.persistAged(w.receiver))
		w.lastAged = now
	}
	w.known, w.running = true, running
	if !store.hasPending(w.receiver) {
		return false, false
	}
	if !running {
		return false, true
	}
	// Held through the send, so an interrupt of this pane runs with no delivery in flight,
	// and the next reading after it is a fresh one.
	lock := store.paneLock(w.receiver)
	lock.Lock()
	defer lock.Unlock()
	snap := store.snapshot(w.receiver)
	switch step, inject, notice := deliveryAction(snap, strand.CreelHooks); step {
	case deliveryTypeInject:
		typed := w.typeInject(strand, inject)
		if !typed && strand.CreelHooks {
			return w.wakeHookStrand(strand, now), true
		}
		return typed, true
	case deliveryWakeHook:
		return w.wakeHookStrand(strand, now), true
	case deliveryTypeNotice:
		return w.typeNotice(strand, notice), true
	default:
		return w.remind(strand, snap, now), true
	}
}

// deliveryStep names what one probe of a live strand does.
type deliveryStep int

const (
	// deliveryTypeInject types a queued inject.
	deliveryTypeInject deliveryStep = iota
	// deliveryWakeHook wakes a strand whose session runs creel's hook delivery.
	deliveryWakeHook
	// deliveryTypeNotice types a notice's line.
	deliveryTypeNotice
	// deliveryRemind reminds a pane-mail strand of its unread mail.
	deliveryRemind
)

// deliveryAction picks the step for a live strand, with the inject or notice that step types.
// The first queued inject with no live hold, or from the hold's owner, comes first.
// Otherwise a hook strand, marked by creelHooks, is woken,
// and any other strand gets its oldest notice or else the reminder.
func deliveryAction(snap deliverySnapshot, creelHooks bool) (step deliveryStep, inject QueuedInject, notice Message) {
	for _, queued := range snap.injects {
		if snap.holdOwner == "" || queued.From == snap.holdOwner {
			return deliveryTypeInject, queued, Message{}
		}
	}
	if creelHooks {
		return deliveryWakeHook, QueuedInject{}, Message{}
	}
	if len(snap.notices) > 0 {
		return deliveryTypeNotice, QueuedInject{}, snap.notices[0]
	}
	return deliveryRemind, QueuedInject{}, Message{}
}

// hookWakeStep names what a wake of a hook strand does next.
type hookWakeStep int

const (
	// hookWakeNothing leaves the strand as it is.
	hookWakeNothing hookWakeStep = iota
	// hookWakeReadIdleness asks for the strand's idleness.
	hookWakeReadIdleness
	// hookWakeReadWaiterEnd asks for the time the strand's last waiter ended.
	hookWakeReadWaiterEnd
	// hookWakeRing rings the strand's idle waiter.
	hookWakeRing
	// hookWakeBell types the bell line.
	hookWakeBell
)

// hookWakeFacts are what is read so far about whether to ring or bell a hook strand.
type hookWakeFacts struct {
	// ids are the strand's claimable messages.
	ids  []int64
	mark wakeMark
	// waiting says an idle waiter is registered.
	waiting bool
	now     time.Time

	idleRead bool
	idleness Idleness

	waiterEndRead bool
	waiterEnd     time.Time
}

// judgeHookWake names the ring, the bell, nothing or the read due before one of them can be told.
// answered says the standing ring is to be marked answered.
// The idle waiter is rung for a claimable set that differs from the last one rung, while no turn is in progress.
// After a ring, no turn counts only once a turn end followed it, or when the pane decided the reading.
// A set not yet belled is belled once no ring can reach it:
// past ringAnswerWindow for an unanswered ring, and otherwise after bellGrace with no waiter live.
func judgeHookWake(facts hookWakeFacts) (next hookWakeStep, answered bool) {
	ids, mark, idleness := facts.ids, facts.mark, facts.idleness
	if len(ids) == 0 {
		return hookWakeNothing, false
	}
	ringable := facts.waiting && !slices.Equal(ids, mark.ids)
	belled := len(mark.bellIDs) > 0 && slices.Equal(ids, mark.bellIDs)
	if belled && !ringable {
		return hookWakeNothing, false
	}
	if !facts.idleRead {
		return hookWakeReadIdleness, false
	}
	unanswered := !mark.at.IsZero() && !mark.answered
	if unanswered && !idleness.NoTurn {
		answered, unanswered = true, false
	}
	if ringable && idleness.NoTurn && (mark.at.IsZero() || idleness.TurnEndedAt.IsZero() || idleness.TurnEndedAt.After(mark.at)) {
		return hookWakeRing, answered
	}
	if belled {
		return hookWakeNothing, answered
	}
	woken := !mark.at.IsZero() && !idleness.TurnEndedAt.After(mark.at)
	if (unanswered || woken) && facts.now.Sub(mark.at) < ringAnswerWindow {
		return hookWakeNothing, answered
	}
	if !unanswered {
		switch {
		case facts.waiting:
			return hookWakeNothing, answered
		case !facts.waiterEndRead:
			return hookWakeReadWaiterEnd, answered
		case facts.now.Sub(facts.waiterEnd) < bellGrace:
			return hookWakeNothing, answered
		}
	}
	return hookWakeBell, answered
}

// wakeHookStrand wakes a strand whose session runs creel's hook delivery, and reports whether it rang or typed the bell.
// It rings the idle waiter when the strand's claimable ids are non-empty and differ from those of its last ring.
// It also needs a registered waiter and a reading of no turn in progress, whatever the input box holds.
// A woken turn records no prompt submit.
// After a ring, a reading counts as no turn only once a turn end was recorded after the ring.
// A reading the pane decided has no turn end time and is taken as it reads.
// A probe that reads a turn in progress after a ring marks the ring answered.
// When it does not ring, it types the bell for a claimable set no bell was typed for.
// Within ringAnswerWindow of a ring, it types no bell.
// It types none while the ring stands unanswered or no turn end was read after the ring.
// The turn an answered ring woke, queued or running, ends in a Stop that hands out the mail that arrived since.
// Past that window an unanswered ring is followed by the bell at once; otherwise the bell waits for bellGrace with no waiter live.
func (w *worker) wakeHookStrand(strand Strand, now time.Time) bool {
	store := w.scheduler.store
	facts := hookWakeFacts{now: now}
	facts.ids, facts.mark, facts.waiting = store.hookWakeState(strand.Name)
	for {
		next, answered := judgeHookWake(facts)
		if answered {
			store.markRingAnswered(strand.Name)
			facts.mark.answered = true
		}
		switch next {
		case hookWakeReadIdleness:
			idleness, err := w.scheduler.delivery.Idle(strand)
			w.report("idle", err)
			if err != nil {
				return false
			}
			facts.idleRead, facts.idleness = true, idleness
		case hookWakeReadWaiterEnd:
			facts.waiterEndRead, facts.waiterEnd = true, store.lastHookWaiterEnd(strand.Name)
		case hookWakeRing:
			return store.ringHook(strand, facts.ids, now)
		case hookWakeBell:
			return w.typeBell(strand, facts.ids)
		default:
			return false
		}
	}
}

// typeBell types BellLine into a hook strand once it is idle, and reports whether it typed the line.
// It records the bell for the claimable set ids once the line landed or may still stand in the input box.
// Such a line is never typed again for the same set.
// A busy send, a line cleared from the box again included, records nothing, so the bell stays due.
// Every send it makes logs one `creel bell` line.
func (w *worker) typeBell(strand Strand, ids []int64) bool {
	store := w.scheduler.store
	if !w.idle(strand) {
		return false
	}
	err := w.scheduler.delivery.Send(strand, BellLine)
	outcome := "sent"
	switch {
	case errors.Is(err, ErrNotLanded):
		outcome = "not-landed"
	case errors.Is(err, ErrBusy):
		outcome = "busy"
	case err != nil:
		outcome = "failed"
	}
	attrs := []any{"strand", strand.Name, "ids", ids, "outcome", outcome}
	if outcome == "failed" {
		attrs = append(attrs, "error", err)
	}
	logger.Info("creel bell", attrs...)
	switch {
	case err == nil, errors.Is(err, ErrNotLanded):
		w.report("send", nil)
		store.markBell(strand.Name, ids)
		w.report("journal", store.noteStall(w.receiver, ""))
		return true
	default:
		if !errors.Is(err, ErrBusy) {
			w.report("send", err)
		}
		return false
	}
}

// locate finds the receiver's strand and reports whether its TTL runs: it is live and no pause covers it.
// An error reading the strands or the pause counts as a TTL that does not run: nothing is typed and the TTL is frozen.
func (w *worker) locate() (Strand, bool) {
	strands, err := w.scheduler.delivery.Strands()
	w.report("strands", err)
	if err != nil {
		return Strand{}, false
	}
	strand, found := findStrand(strands, w.receiver)
	if !found || !strand.Live {
		return strand, false
	}
	paused, err := w.scheduler.delivery.Paused(strand)
	w.report("pause", err)
	return strand, err == nil && !paused
}

// idle reports whether the strand may be typed into; an error counts as not idle.
// Every reading goes to the stall journal, an error as a reading with no reason.
func (w *worker) idle(strand Strand) bool {
	answer, err := w.scheduler.delivery.Idle(strand)
	w.report("idle", err)
	stall := answer.Stall
	if err != nil {
		stall = ""
	}
	w.report("journal", w.scheduler.store.noteStall(w.receiver, stall))
	return err == nil && answer.Idle
}

// typeInject types the inject once the receiver is idle, journaling a sending event first and the outcome after.
// A command inject outside the closed set is journaled expired at once, with nothing typed.
// An inject that left the queue meanwhile, such as a withdrawn one, is not typed.
// It reports whether the inject was typed or so dropped.
func (w *worker) typeInject(strand Strand, inject QueuedInject) bool {
	store := w.scheduler.store
	// A journal can hold a command outside the closed set, which no delivery can run;
	// requeued, it would head the receiver's queue until its time to live ran out.
	if !inject.Command.IsZero() {
		if err := inject.Command.validate(); err != nil {
			w.report("send", err)
			w.report("journal", store.settleInject(inject.ID, eventExpired))
			return true
		}
	}
	if !w.idle(strand) {
		return false
	}
	marked, err := store.markSending(inject.ID)
	if err != nil {
		w.report("journal", err)
	}
	if !marked {
		return false
	}
	if inject.Command.IsZero() {
		err = w.scheduler.delivery.Send(strand, injectLine(inject))
	} else {
		err = w.scheduler.delivery.Command(strand, inject.Command)
	}
	switch {
	case err == nil:
		w.report("send", nil)
		w.report("journal", store.settleInject(inject.ID, eventInjected))
		w.report("journal", store.noteStall(w.receiver, ""))
		return true
	case errors.Is(err, ErrNotLanded):
		w.report("send", nil)
		w.report("journal", store.settleInject(inject.ID, eventUnconfirmed))
		w.report("journal", store.noteStall(w.receiver, ""))
		return true
	default:
		if !errors.Is(err, ErrBusy) {
			w.report("send", err)
		}
		w.report("journal", store.requeue(inject.ID))
		return false
	}
}

// typeNotice types the notice's line once the receiver is idle, and reports whether it typed the line.
// It journals the notice read once the line landed or may still stand in the input box.
// No tool-boundary claim hands out the line while it is being typed.
// It types nothing when a claim took the notice first.
// A busy send, a line cleared from the box again included, leaves the notice unread and unreserved.
func (w *worker) typeNotice(strand Strand, notice Message) bool {
	store := w.scheduler.store
	if !w.idle(strand) || !store.reserveNotice(w.receiver, notice.ID) {
		return false
	}
	err := w.scheduler.delivery.Send(strand, MessageLine(notice))
	switch {
	case err == nil, errors.Is(err, ErrNotLanded):
		w.report("send", nil)
		w.report("journal", store.markNoticeRead(w.receiver, notice.ID))
		w.report("journal", store.noteStall(w.receiver, ""))
		return true
	default:
		if !errors.Is(err, ErrBusy) {
			w.report("send", err)
		}
		store.releaseNotice(w.receiver, notice.ID)
		return false
	}
}

// remind types the reminder line when the receiver has unread mail, the backoff allows it and the receiver is idle,
// and reports whether it typed the line.
func (w *worker) remind(strand Strand, snap deliverySnapshot, now time.Time) bool {
	if len(snap.unread) == 0 {
		return false
	}
	ids := make([]int64, len(snap.unread))
	for i, msg := range snap.unread {
		ids[i] = msg.ID
	}
	due, step := reminderDue(snap.reminder, snap.hasReminder, ids, now)
	if !due || !w.idle(strand) {
		return false
	}
	err := w.scheduler.delivery.Send(strand, composeReminder(snap.unread, snap.holdOwner))
	switch {
	case err == nil, errors.Is(err, ErrNotLanded):
		w.report("send", nil)
		w.report("journal", w.scheduler.store.journalReminded(w.receiver, ids, step))
		w.report("journal", w.scheduler.store.noteStall(w.receiver, ""))
		return true
	default:
		if !errors.Is(err, ErrBusy) {
			w.report("send", err)
		}
		return false
	}
}

// deliverableReceiver reports whether creel may type into the named receiver: any strand, an orch strand included, and no program.
func deliverableReceiver(name string) bool {
	_, err := agentname.Parse(name)
	return err == nil
}

// hasPending reports whether receiver has a queued inject or unread mail to deliver.
// A hold's muting is not considered, so what a hold keeps back still counts as pending.
func (s *Store) hasPending(receiver string) bool {
	if !deliverableReceiver(receiver) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.state.injects {
		if entry.Receiver == receiver && entry.Outcome == injectQueued {
			return true
		}
	}
	for _, msg := range s.state.messages {
		if msg.Holder == receiver && msg.Status == StatusUnread {
			return true
		}
	}
	return false
}

// pendingReceivers returns the receivers the pool shows with a queued inject or unread mail, in name order.
func (s *Store) pendingReceivers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for _, entry := range s.state.injects {
		if entry.Outcome == injectQueued {
			seen[entry.Receiver] = true
		}
	}
	for _, msg := range s.state.messages {
		if msg.Status == StatusUnread {
			seen[msg.Holder] = true
		}
	}
	var receivers []string
	for receiver := range seen {
		if deliverableReceiver(receiver) {
			receivers = append(receivers, receiver)
		}
	}
	sort.Strings(receivers)
	return receivers
}

// lastHookWaiterEnd returns the later of the store's opening and the clock time strand's last hook waiter ended.
func (s *Store) lastHookWaiterEnd(strand string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ended := s.waiterEnds[strand]; ended.After(s.opened) {
		return ended
	}
	return s.opened
}

// markRingAnswered marks strand's last ring answered.
func (s *Store) markRingAnswered(strand string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mark, ok := s.wakeMarks[strand]; ok {
		mark.answered = true
		s.wakeMarks[strand] = mark
	}
}

// markBell records that the bell was typed for the claimable set ids.
// It keeps the strand's ring time and whether that ring was answered.
func (s *Store) markBell(strand string, ids []int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mark := s.wakeMarks[strand]
	mark.bellIDs = ids
	s.wakeMarks[strand] = mark
}

// mailSequence returns a counter that grows with every post, reply, return and inject.
func (s *Store) mailSequence() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mailSeq
}

// deliverySnapshot is what a worker needs to decide one probe.
type deliverySnapshot struct {
	// injects are the queued injects in the order they are typed.
	injects []QueuedInject
	// holdOwner is the owner of a live hold on the receiver, empty when there is none.
	holdOwner string
	// notices are unreserved unread notices, oldest first, each typed as its own line; under a hold, the hold owner's only.
	notices []Message
	// unread are the other unread messages the receiver is reminded about; under a hold, only the hold owner's.
	unread      []Message
	reminder    reminderEntry
	hasReminder bool
}

// snapshot returns the deliverySnapshot of receiver as the pool stands now.
func (s *Store) snapshot(receiver string) deliverySnapshot {
	snap := deliverySnapshot{injects: s.Queued(receiver)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if hold := s.liveHoldLocked(receiver); hold != nil {
		snap.holdOwner = hold.Owner
	}
	for id, msg := range s.state.messages {
		if msg.Holder != receiver || msg.Status != StatusUnread || (snap.holdOwner != "" && msg.From != snap.holdOwner) {
			continue
		}
		if isNotice(msg) && s.reserved[id] == "" {
			snap.notices = append(snap.notices, *msg)
		} else {
			snap.unread = append(snap.unread, *msg)
		}
	}
	sort.Slice(snap.notices, func(i, j int) bool { return snap.notices[i].ID < snap.notices[j].ID })
	sort.Slice(snap.unread, func(i, j int) bool { return snap.unread[i].ID < snap.unread[j].ID })
	snap.reminder, snap.hasReminder = s.state.reminders[receiver]
	return snap
}

// ageInjects charges every inject queued for receiver its elapsed time against its TTL.
// The time counts from the later of since and the inject's posting, up to now.
// An inject whose consumed time reaches its TTL expires.
func (s *Store) ageInjects(receiver string, since, now time.Time) error {
	return s.do(func() error {
		for _, entry := range s.queuedEntriesLocked(receiver) {
			from := since
			if entry.Posted.After(from) {
				from = entry.Posted
			}
			elapsed := now.Sub(from)
			if elapsed <= 0 {
				continue
			}
			entry.Consumed += elapsed
			if entry.Consumed >= entry.TTL {
				if err := s.settleInjectLocked(entry.ID, eventExpired); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// remainingTTL returns the shortest remaining TTL among the injects queued for receiver: the TTL less consumed time.
// The second result reports whether any inject is queued.
func (s *Store) remainingTTL(receiver string) (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var shortest time.Duration
	var queued bool
	for _, entry := range s.queuedEntriesLocked(receiver) {
		if remaining := entry.TTL - entry.Consumed; !queued || remaining < shortest {
			shortest, queued = remaining, true
		}
	}
	return shortest, queued
}

// queuedEntriesLocked returns the injects still queued for receiver, oldest first.
func (s *Store) queuedEntriesLocked(receiver string) []*injectEntry {
	var entries []*injectEntry
	for _, entry := range s.state.injects {
		if entry.Receiver == receiver && entry.Outcome == injectQueued {
			entries = append(entries, entry)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	return entries
}

// persistAged journals the TTL each inject queued for receiver has consumed since its last aged event.
func (s *Store) persistAged(receiver string) error {
	return s.do(func() error {
		for _, entry := range s.queuedEntriesLocked(receiver) {
			seconds := int64(entry.Consumed / time.Second)
			if seconds == s.agedWritten[entry.ID] {
				continue
			}
			exact := entry.Consumed
			if err := s.writer.append(record{Event: eventAged, ID: entry.ID, ConsumedSeconds: seconds}); err != nil {
				return err
			}
			entry.Consumed = exact
			s.agedWritten[entry.ID] = seconds
		}
		return nil
	})
}

// markSending journals that the inject is about to be typed, before the send is attempted.
// It reports whether the inject may be typed, which it may not once it is no longer queued.
func (s *Store) markSending(id int64) (bool, error) {
	marked := false
	err := s.do(func() error {
		entry := s.state.injects[id]
		if entry == nil || entry.Outcome != injectQueued {
			return nil
		}
		err := s.writer.append(record{Event: eventSending, ID: id})
		marked = err == nil
		return err
	})
	return marked, err
}

// requeue puts an inject whose send is to be tried again back in its receiver's queue and journals that,
// so it is still queued after a restart.
// The inject is back in the queue also when the journal write fails.
func (s *Store) requeue(id int64) error {
	return s.do(func() error {
		entry := s.state.injects[id]
		if entry == nil || entry.Outcome != injectSending {
			return nil
		}
		// Queued before the append: an append that opens a new day carries only queued injects out of the files it deletes.
		entry.Outcome = injectQueued
		return s.writer.append(record{Event: eventRequeued, ID: id})
	})
}

// settleInject journals the end of an inject (injected, unconfirmed or expired) and answers a wait on it.
func (s *Store) settleInject(id int64, event string) error {
	return s.do(func() error { return s.settleInjectLocked(id, event) })
}

// settleInjectLocked journals the end of an inject and answers its waiters.
// An expired inject journals and answers with the receiver's fresh stall at that moment, when there is one.
func (s *Store) settleInjectLocked(id int64, event string) error {
	var standing stallNote
	if entry := s.state.injects[id]; entry != nil && event == eventExpired {
		standing, _ = s.freshStallLocked(entry.Receiver)
	}
	if err := s.writer.append(record{Event: event, ID: id, Reason: string(standing.stall)}); err != nil {
		return err
	}
	kinds := map[string]OutcomeKind{eventInjected: OutcomeInjected, eventUnconfirmed: OutcomeUnconfirmed, eventExpired: OutcomeExpired}
	s.answerLocked(waitKey{kind: waitInject, id: id}, Outcome{Kind: kinds[event], Stall: standing.stall, StallAt: standing.at})
	return nil
}

// noteStall records the stall read for receiver.
// Journals a stalled record when a non-empty stall differs from the standing one or the standing reading went stale.
// Every non-empty reading stamps the time it was read.
// It tells each waiter on the receiver's queued injects the stall when it differs from what that waiter was last told.
// An empty stall clears the receiver's entry with no record and resets what those waiters were told.
func (s *Store) noteStall(receiver string, stall Stall) error {
	return s.do(func() error {
		now := s.clock.Now()
		if stall == "" {
			delete(s.stalls, receiver)
			s.tellStallLocked(receiver, "", stallNote{})
			return nil
		}
		note, standing := s.stalls[receiver]
		if standing && note.stall == stall && now.Sub(note.readAt) <= stallFreshness {
			note.readAt = now
			s.stalls[receiver] = note
		} else {
			note = stallNote{stall: stall, at: now, readAt: now}
			s.stalls[receiver] = note
			if err := s.writer.append(record{Event: eventStalled, To: receiver, Reason: string(stall)}); err != nil {
				return err
			}
		}
		s.tellStallLocked(receiver, stall, note)
		return nil
	})
}

// tellStallLocked records stall as told to each waiter on receiver's queued injects whose last told stall differs;
// each such waiter is notified of note unless stall is empty.
func (s *Store) tellStallLocked(receiver string, stall Stall, note stallNote) {
	for _, entry := range s.queuedEntriesLocked(receiver) {
		for _, waiter := range s.waiters[waitKey{kind: waitInject, id: entry.ID}] {
			if waiter.told == stall {
				continue
			}
			waiter.told = stall
			if stall != "" {
				waiter.notify(StallNote{Stall: note.stall, At: note.at})
			}
		}
	}
}

// paneReserver is the reservation holder of a notice the pane path is typing.
// No agent name equals it, so no read or claim by an agent releases the reservation.
const paneReserver = "\x00pane"

// reserveNotice reserves the notice id held by receiver for the pane path.
// It reports whether the reservation was made.
// It is refused when the notice left the receiver, was read or is already reserved.
func (s *Store) reserveNotice(receiver string, id int64) bool {
	reserved := false
	_ = s.do(func() error {
		msg := s.state.messages[id]
		if msg == nil || msg.Holder != receiver || msg.Status != StatusUnread || s.reserved[id] != "" {
			return nil
		}
		s.reserved[id] = paneReserver
		reserved = true
		return nil
	})
	return reserved
}

// releaseNotice drops the pane path's reservation of the notice id after a send that typed nothing.
// It answers a wait for receiver's mail, since the notice is back.
func (s *Store) releaseNotice(receiver string, id int64) {
	_ = s.do(func() error {
		if s.reserved[id] == paneReserver {
			delete(s.reserved, id)
			s.answerMailWaitsLocked(receiver)
		}
		return nil
	})
}

// markNoticeRead drops the pane path's reservation of the notice id and journals it read by receiver:
// the pane the notice was typed into.
// A notice that left the receiver meanwhile is not journaled.
func (s *Store) markNoticeRead(receiver string, id int64) error {
	return s.do(func() error {
		if s.reserved[id] == paneReserver {
			delete(s.reserved, id)
		}
		msg := s.state.messages[id]
		if msg == nil || msg.Holder != receiver || msg.Status != StatusUnread {
			return nil
		}
		return s.journalReadLocked(msg, receiver)
	})
}

// journalReminded records a reminder typed to receiver about the unread ids, at the given backoff step.
func (s *Store) journalReminded(receiver string, ids []int64, step int) error {
	return s.do(func() error {
		return s.writer.append(record{Event: eventReminded, To: receiver, Step: step, Unread: ids})
	})
}

// wakeChaserLocked tells the chase of holder's messages that the pool changed.
// The caller holds the scheduler's mutex.
func (s *Scheduler) wakeChaserLocked(holder string) {
	if running := s.chasers[holder]; running != nil {
		select {
		case running.wake <- struct{}{}:
		default:
		}
		return
	}
	if !s.store.chasePending(holder) {
		return
	}
	started := &chaser{scheduler: s, holder: holder, wake: make(chan struct{}, 1), lastError: map[string]string{}}
	s.chasers[holder] = started
	s.wg.Add(1)
	go started.run()
}
