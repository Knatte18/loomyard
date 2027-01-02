// scheduler.go holds the farm's lease queue: which runs hold its slots, which wait for them, and in what order.
// It also starts live trims of each root's caches, and holds new grants back while the caches wait for a trim.

package farmserve

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
)

// leaseKey names one lease: the connection that asked for it and the run id picked there.
type leaseKey struct {
	caller string
	runID  uint32
}

// lease is one request, queued or granted.
type lease struct {
	key     leaseKey
	request farmwire.LeaseRequest
	// slots is the request's slot count within the farm's pool.
	slots int
	// numbers are the numbers of the slots a granted run holds, from 1; nil while the request waits.
	numbers []int
	// since is when a queued request arrived, or when a granted run was granted.
	since  time.Time
	answer func(farmwire.LeaseAnswer)
}

// alone reports whether l asks for the whole pool, and so to have the farm to itself.
// A count the pool clips is no such request, since a pool of one slot would clip many.
func (l lease) alone() bool { return l.request.Slots <= 0 }

// rootPressure is how a root's caches weigh on a grant.
type rootPressure struct {
	// hold is why the grant must wait for a trim, "" when it need not.
	hold string
	// pastMark says the caches have passed their low mark, so a live trim is due.
	pastMark bool
	// shortMB is what the free space lacks of its floor in MB, 0 when a trim of the caches gives the root none.
	shortMB int64
}

// rootGauge is a root as weighed before a grant.
type rootGauge interface {
	// pressure returns how the root weighs on a grant beside active runs that hold slots on it.
	// An error says the root is not usable.
	pressure(active int) (rootPressure, error)
	// trim removes the caches' least recently used items, down to the trim's target and at least shortMB of them.
	trim(shortMB int64)
	// trimLive removes as much as trim does, but only items a running run survives losing.
	// It removes only those no run used since since, the grant of the oldest run that holds slots on the root.
	trimLive(since time.Time, shortMB int64)
	// freeMB returns the root's free space in MB.
	freeMB() (int64, error)
	// sizeMB returns the root's size in MB.
	sizeMB() (int64, error)
}

// rootState is one root of the scheduler with the state of its trims, which the scheduler's lock guards.
type rootState struct {
	gauge rootGauge
	// disk says it is the disk root.
	disk bool
	// hold names the trim the last weighed grant on the root waits for.
	hold string
	// trimming is set while a trim runs.
	// trimmed is set once a trim ran, until the next weighing of the queue's head.
	trimming, trimmed bool
	// liveTrimming is set while a live trim runs, which holds no grant.
	// liveTrimSpent is set once a live trim starts, until a run is granted slots on the root or releases them.
	liveTrimming, liveTrimSpent bool
	// ended is when a run last released slots on the root, or when the scheduler was made.
	ended time.Time
}

// scheduler hands out the farm's slots to the runs of every caller, a higher priority first and then by arrival.
// A waiting request for the whole pool is passed by later requests of farmwire.LockHolderPriority alone,
// and no other run starts while it holds the farm.
// Each run holds its slots on one root, the RAM root or the disk root, and only that root is weighed for it.
// A root's caches past their low mark start a live trim beside the runs,
// at most one per change of the runs that hold slots on the root.
// Caches over their bound, or the root's free space under its floor, hold the grant at the head of the queue.
// The floor is higher for each run on the root, so no two grants are weighed by the same reading of it.
// A live trim, or a run that ends, lifts the hold when it brings the root back within its limits.
// Otherwise the hold lasts until no run holds slots on the root;
// a trim then runs, and only free space still under its floor refuses the request, as busy.
// It is safe for concurrent use.
type scheduler struct {
	ram *rootState
	// disk is nil for a farm with no disk root, whose requests all go to the RAM root.
	disk *rootState
	now  func() time.Time
	// background runs a live trim apart from the goroutine whose call started it.
	background func(trim func())
	// ownUser says the farm serves as the operator's own user, which its refusals' way forward follows.
	ownUser bool

	mu sync.Mutex
	// slots is the farm's pool, which resize changes while runs hold and wait for it.
	slots int
	// queue holds the waiting requests in the order they are granted.
	queue   []lease
	holders []lease
	// hold names the trim new grants wait for, "" while none waits.
	hold string
	// watchers are signalled when the holders, the queue or the hold change.
	watchers map[chan struct{}]bool
	// pauses are what every new grant waits for beside the trims, those of updates first.
	// The queue report names the first.
	pauses []*grantPause
}

// grantPause is one pause of the farm's grants.
type grantPause struct {
	reason string
	// idle is closed once no run holds slots, and told says it is.
	idle chan struct{}
	told bool
}

// newScheduler returns a scheduler of slots slots, which weighs ram, the RAM root, before a grant.
// now tells the time a report names.
func newScheduler(slots int, ram rootGauge, now func() time.Time) *scheduler {
	return &scheduler{
		slots: slots, ram: &rootState{gauge: ram, ended: now()}, now: now, watchers: map[chan struct{}]bool{},
		background: func(trim func()) { go trim() },
	}
}

// useDisk has the scheduler weigh disk, the disk root, before the grant of a request that names it.
// Call it before the first request.
func (s *scheduler) useDisk(disk rootGauge) {
	s.disk = &rootState{gauge: disk, disk: true, ended: s.now()}
}

// rootOf returns the root the run of l holds its slots on.
func (s *scheduler) rootOf(l lease) *rootState {
	if s.disk != nil && l.request.Storage == farmwire.StorageDisk {
		return s.disk
	}
	return s.ram
}

// holdersLocked returns how many runs hold slots on root, and when the oldest of them was granted, zero for none.
// The caller holds mu.
func (s *scheduler) holdersLocked(root *rootState) (count int, oldest time.Time) {
	for _, held := range s.holders {
		if s.rootOf(held) != root {
			continue
		}
		count++
		if oldest.IsZero() || held.since.Before(oldest) {
			oldest = held.since
		}
	}
	return count, oldest
}

// use returns when the oldest run that holds slots on root was granted them, zero for none.
// It also returns when a run last released slots there, or when the scheduler was made.
func (s *scheduler) use(root *rootState) (oldest, ended time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, oldest = s.holdersLocked(root)
	return oldest, root.ended
}

// activeInRAM returns how many runs hold slots on the RAM root.
func (s *scheduler) activeInRAM() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	active, _ := s.holdersLocked(s.ram)
	return active
}

// landingHolds reports whether a run whose landing holds a parent lock holds slots.
func (s *scheduler) landingHolds() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.holders, func(held lease) bool { return held.request.Priority >= farmwire.LockHolderPriority })
}

// request queues caller's request and grants it once it is first in the queue and enough slots are free.
// A slot count of 0, or above the pool, asks for the whole pool, and every request asks for at least one slot.
// answer is called once, with the grant or the refusal, unless the request is cancelled while it waits.
// It is called outside the scheduler's lock, on the goroutine whose call decided it, so it must not block.
// A trim the request waits for may run on the calling goroutine.
func (s *scheduler) request(caller string, request farmwire.LeaseRequest, answer func(farmwire.LeaseAnswer)) {
	s.mu.Lock()
	s.enqueueLocked(lease{
		key: leaseKey{caller, request.RunID}, request: request, slots: leaseSlots(request, s.slots), since: s.now(), answer: answer,
	})
	s.mu.Unlock()
	s.grant()
}

// enqueueLocked puts added, which arrived after every queued request, into the queue at its place in the grant order.
// It stands behind the requests of its priority or above.
// Below farmwire.LockHolderPriority it also stands behind every request for the whole pool.
// The caller holds mu.
func (s *scheduler) enqueueLocked(added lease) {
	first := 0
	if added.request.Priority < farmwire.LockHolderPriority {
		for at, queued := range s.queue {
			if queued.alone() {
				first = at + 1
			}
		}
	}
	at := slices.IndexFunc(s.queue[first:], func(queued lease) bool { return queued.request.Priority < added.request.Priority })
	if at < 0 {
		s.queue = append(s.queue, added)
		return
	}
	s.queue = slices.Insert(s.queue, first+at, added)
}

// leaseSlots returns the slots request takes from a pool of pool slots.
// A count of 0, or above the pool, asks for the whole pool.
// A request always asks for at least one slot, so it waits on an empty pool instead of being granted with none.
func leaseSlots(request farmwire.LeaseRequest, pool int) int {
	slots := request.Slots
	if slots <= 0 || slots > pool {
		slots = pool
	}
	return max(slots, 1)
}

// resize makes pool the farm's slot count and grants what then fits.
// Each queued request's count is clipped again, so none waits for more slots than the pool holds.
// Granted runs keep their slots: a pool that shrinks below them grants nothing new until enough of them end.
// A trim the queue waits for may run on the calling goroutine.
func (s *scheduler) resize(pool int) {
	s.mu.Lock()
	changed := pool != s.slots
	s.slots = pool
	for at := range s.queue {
		queued := &s.queue[at]
		queued.slots = leaseSlots(queued.request, pool)
	}
	s.mu.Unlock()
	if changed {
		s.grant()
	}
}

// pool returns the farm's slot count.
func (s *scheduler) pool() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slots
}

// cancel drops caller's queued request of runID, or releases the run when it is granted.
func (s *scheduler) cancel(caller string, runID uint32) {
	key := leaseKey{caller, runID}
	s.mu.Lock()
	waiting := slices.DeleteFunc(s.queue, func(queued lease) bool { return queued.key == key })
	s.queue = nil
	// A cancelled request for the whole pool may have held a later request behind one of a lower priority.
	for _, queued := range waiting {
		s.enqueueLocked(queued)
	}
	s.mu.Unlock()
	s.release(caller, runID)
}

// release frees the slots of caller's granted run runID and grants what then fits.
// A run that holds none is left alone.
// A trim the queue waits for may run on the calling goroutine.
func (s *scheduler) release(caller string, runID uint32) {
	key := leaseKey{caller, runID}
	s.mu.Lock()
	s.holders = slices.DeleteFunc(s.holders, func(held lease) bool {
		if held.key != key {
			return false
		}
		root := s.rootOf(held)
		root.liveTrimSpent, root.ended = false, s.now()
		return true
	})
	s.mu.Unlock()
	s.grant()
}

// grant answers the requests at the head of the queue for as long as the head's slots are free.
// A live trim the weighing starts runs in the background.
// A head held for a trim stays queued;
// once no run holds slots on its root, the trim runs on the calling goroutine, and the queue is weighed again.
func (s *scheduler) grant() {
	for {
		pass := s.grantHeads(s.measure())
		if pass.liveTrim {
			s.background(func() { s.runLiveTrim(pass.root, pass.liveSince, pass.shortMB) })
		}
		if pass.trim {
			pass.root.gauge.trim(pass.shortMB)
			s.mu.Lock()
			pass.root.trimming, pass.root.trimmed = false, true
			s.mu.Unlock()
		}
		if !pass.trim && !pass.again {
			return
		}
	}
}

// runLiveTrim trims root, live, of what no run used since since, by shortMB at least, then weighs the queue again:
// a live trim that brought the root back within its limits lifts the hold before the runs end.
func (s *scheduler) runLiveTrim(root *rootState, since time.Time, shortMB int64) {
	root.gauge.trimLive(since, shortMB)
	s.mu.Lock()
	root.liveTrimming = false
	s.mu.Unlock()
	s.grant()
}

// grantPass is what one granting pass leaves its caller to do.
type grantPass struct {
	// root is the root either trim is of.
	root *rootState
	// trim says the caller is to run a trim, which the pass has marked as running.
	trim bool
	// liveTrim says the caller is to start a live trim of what no run used since liveSince, marked as running.
	liveTrim  bool
	liveSince time.Time
	// shortMB is what either trim is to free at least, in MB.
	shortMB int64
	// again says the queue's head needed a measurement the pass was not given, so the caller measures again.
	again bool
}

// measurement is one reading of a root's pressure.
type measurement struct {
	// root is the root whose pressure was read, nil when none was; the other fields are set only then.
	root     *rootState
	pressure rootPressure
	err      error
	// active is how many runs held slots on the root at the reading.
	active int
}

// measure reads the pressure of the next request's root when a weighing of that request needs it:
// the root is not being trimmed, and the slots of the queue's head are free.
// The caches of the RAM root are walked, so it never runs under the lock.
func (s *scheduler) measure() measurement {
	s.mu.Lock()
	free := s.freeSlotsLocked()
	next := s.nextLocked()
	if next < 0 || s.standingHoldLocked() != "" || s.queue[next].slots > free || s.rootOf(s.queue[next]).trimming {
		s.mu.Unlock()
		return measurement{}
	}
	root := s.rootOf(s.queue[next])
	active, _ := s.holdersLocked(root)
	s.mu.Unlock()
	pressure, err := root.gauge.pressure(active)
	return measurement{root: root, pressure: pressure, err: err, active: active}
}

// freeSlotsLocked returns how many slots a new run may take now, below 0 while the pool is lowered under what runs hold.
// It is 0 while a run has the farm to itself, also when the pool grew since that run was granted.
// The caller holds mu.
func (s *scheduler) freeSlotsLocked() int {
	free := s.slots
	for _, held := range s.holders {
		if held.alone() {
			return 0
		}
		free -= held.slots
	}
	return free
}

// standingHoldLocked returns the update or the pause every new grant waits for, and "" while neither stands.
// The caller holds mu.
func (s *scheduler) standingHoldLocked() string {
	if len(s.pauses) == 0 {
		return ""
	}
	return s.pauses[0].reason
}

// nextLocked returns the index of the queued request the next grant considers, or -1 when there is none.
// The queue is granted in its own order, so it is the head.
// The caller holds mu.
func (s *scheduler) nextLocked() int {
	if len(s.queue) == 0 {
		return -1
	}
	return 0
}

// grantHeads answers the requests at the head of the queue whose slots are free, and signals the watchers.
// A request whose slots are not free holds back every request behind it.
// measured is the pressure of the first request's root, read before the pass.
// It answers no request that goes to another root.
// It also answers none once the runs on that root are no longer those the reading was taken beside.
// It returns what the caller is to do next: run a trim, start a live trim or measure again.
// Caches past their low mark start a live trim, unless one runs or a trim starts.
// None starts again until a run is granted slots or releases them after the last one started.
// A pending update or a pause answers nothing: it holds the queue, and is told once no run holds slots.
func (s *scheduler) grantHeads(measured measurement) (pass grantPass) {
	var answers []func()
	s.mu.Lock()
	if hold := s.standingHoldLocked(); hold != "" {
		s.hold = hold
		if len(s.holders) == 0 {
			s.tellIdleLocked()
		}
		s.signalWatchersLocked()
		s.mu.Unlock()
		return grantPass{}
	}
	free := s.freeSlotsLocked()
	var verdict admission
	// weighed is the root the verdict is of, nil before a weighing.
	var weighed *rootState
	for {
		next := s.nextLocked()
		if next < 0 || s.queue[next].slots > free {
			break
		}
		root := s.rootOf(s.queue[next])
		active, _ := s.holdersLocked(root)
		// A weighing that a running trim answers needs no pressure.
		outdated := measured.root != root || active != measured.active
		if outdated && !root.trimming {
			pass.again = true
			break
		}
		if weighed != root {
			verdict, weighed = s.weigh(root, measured), root
		}
		if verdict.hold != "" {
			break
		}
		head := s.queue[next]
		s.queue = slices.Delete(s.queue, next, next+1)
		answer := farmwire.LeaseAnswer{RunID: head.key.runID, Refusal: verdict.refusal}
		if answer.Refusal == "" {
			answer.Granted, answer.Slots, answer.Alone = true, head.slots, head.alone()
			free -= head.slots
			head.since, head.numbers = s.now(), s.freeNumbersLocked(head.slots)
			s.holders = append(s.holders, head)
			root.liveTrimSpent = false
		}
		answers = append(answers, func() { head.answer(answer) })
	}
	switch {
	case verdict.hold != "":
		s.hold, weighed.hold = verdict.hold, verdict.hold
		active, _ := s.holdersLocked(weighed)
		// A trim may remove what a live trim walks, so it waits for the live trim to end.
		pass.trim = active == 0 && !weighed.trimming && !weighed.liveTrimming
		weighed.trimming = weighed.trimming || pass.trim
	case weighed != nil:
		s.hold = ""
	case len(s.queue) == 0 && !s.trimmingLocked():
		s.hold = ""
	}
	if len(s.queue) == 0 {
		s.forgetTrimsLocked()
	}
	if root := measured.root; root != nil && measured.err == nil && measured.pressure.pastMark &&
		!root.liveTrimming && !root.liveTrimSpent && !root.trimming {
		pass.liveTrim, root.liveTrimming, root.liveTrimSpent = true, true, true
		active, oldest := s.holdersLocked(root)
		if pass.liveSince = oldest; active == 0 {
			pass.liveSince = s.now()
		}
	}
	pass.root, pass.shortMB = measured.root, measured.pressure.shortMB
	s.signalWatchersLocked()
	s.mu.Unlock()
	for _, answer := range answers {
		answer()
	}
	return pass
}

// roots returns the scheduler's roots.
func (s *scheduler) roots() []*rootState {
	if s.disk == nil {
		return []*rootState{s.ram}
	}
	return []*rootState{s.ram, s.disk}
}

// trimmingLocked reports whether a trim that holds grants runs on any root.
// The caller holds mu.
func (s *scheduler) trimmingLocked() bool {
	return slices.ContainsFunc(s.roots(), func(root *rootState) bool { return root.trimming })
}

// forgetTrimsLocked drops the mark that a trim ran from each root no trim runs on.
// The mark lasts only for the queue the trim ran for.
// The caller holds mu.
func (s *scheduler) forgetTrimsLocked() {
	for _, root := range s.roots() {
		root.trimmed = root.trimmed && root.trimming
	}
}

// signalWatchersLocked signals every watcher that the holders, the queue or the hold may have changed.
// The caller holds mu.
func (s *scheduler) signalWatchersLocked() {
	for watcher := range s.watchers {
		select {
		case watcher <- struct{}{}:
		default:
		}
	}
}

// holdForUpdate holds every new grant until lift is called, for the update reason names.
// The queue report names reason as its hold, ahead of any pause.
// The granted runs go on.
// It returns a channel that is closed once no run holds slots.
func (s *scheduler) holdForUpdate(reason string) (idle <-chan struct{}, lift func()) {
	held := &grantPause{reason: reason, idle: make(chan struct{})}
	s.mu.Lock()
	s.pauses = slices.Insert(s.pauses, 0, held)
	s.mu.Unlock()
	s.grant()
	return held.idle, func() { s.endPause(held) }
}

// tellIdleLocked tells every pause that no run holds slots.
// The caller holds mu.
func (s *scheduler) tellIdleLocked() {
	for _, pause := range s.pauses {
		if !pause.told {
			close(pause.idle)
			pause.told = true
		}
	}
}

// pause holds every new grant until resume is called, for reason, which the queue report names as its hold.
// The granted runs go on.
// It returns a channel that is closed once no run holds slots.
func (s *scheduler) pause(reason string) (idle <-chan struct{}, resume func()) {
	held := &grantPause{reason: reason, idle: make(chan struct{})}
	s.mu.Lock()
	s.pauses = append(s.pauses, held)
	s.mu.Unlock()
	s.grant()
	return held.idle, func() { s.endPause(held) }
}

// endPause ends held alone and grants what then fits.
func (s *scheduler) endPause(held *grantPause) {
	s.mu.Lock()
	s.pauses = slices.DeleteFunc(s.pauses, func(pause *grantPause) bool { return pause == held })
	s.hold = s.standingHoldLocked()
	s.mu.Unlock()
	s.grant()
}

// admission is how the head of the queue is answered: held for a trim, refused, or granted when both are empty.
type admission struct {
	hold, refusal string
}

// weigh returns how the head of the queue is answered now, by the pressure of its root as measured gives it.
// The caller holds mu.
// A root that cannot be read refuses it.
// Caches over their bound, or free space under its floor, hold it for a live trim or a trim.
// Right after a trim, only free space still under its floor refuses it, as busy.
func (s *scheduler) weigh(root *rootState, measured measurement) admission {
	answer, markConsumed, checkDue := weighRoot(weighFacts{
		disk: root.disk, trimming: root.trimming, hold: root.hold, trimmed: root.trimmed,
		measured: measured, ownUser: s.ownUser,
	})
	if markConsumed {
		root.trimmed = false
	}
	if !checkDue {
		return answer
	}
	free, err := root.gauge.freeMB()
	var size int64
	if err == nil {
		size, err = root.gauge.sizeMB()
	}
	if err != nil {
		return admission{refusal: noRootRefusal(err, root.disk, s.ownUser)}
	}
	return busyAfterTrim(busyFacts{disk: root.disk, freeMB: free, sizeMB: size, ownUser: s.ownUser})
}

// watch returns a channel that holds a signal once the holders, the queue or the hold changed since it was last received,
// and the function that ends the watch.
func (s *scheduler) watch() (<-chan struct{}, func()) {
	changed := make(chan struct{}, 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchers[changed] = true
	return changed, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.watchers, changed)
	}
}

// aloneRunLocked returns the run that has the farm to itself, else the first request that waits to, else nil.
// The caller holds mu.
func (s *scheduler) aloneRunLocked() *farmwire.AloneRun {
	for _, leases := range [][]lease{s.holders, s.queue} {
		at := slices.IndexFunc(leases, lease.alone)
		if at < 0 {
			continue
		}
		found := leases[at]
		peer, hub := callerNames(found.key.caller)
		return &farmwire.AloneRun{
			Peer: peer, Hub: hub, Tier: found.request.Tier, Waiting: found.numbers == nil,
			Since: found.since, ExpectedSeconds: found.request.ExpectedSeconds,
		}
	}
	return nil
}

// report returns the slot count, the runs that hold slots, the requests that wait, in grant order,
// and the trim new grants wait for.
// With a peer it keeps the entries of callers whose key starts with `<peer>/`,
// and its slot count is the farm's less the slots other peers' runs hold.
// With an empty peer it returns the whole farm: every holder and request, and the farm's slot count.
// The hold, the run that has the farm alone or waits to, the farm's pool,
// and the RAM root's size and free space are reported whatever the peer.
// A RAM root that cannot be read reports neither its size nor its free space.
func (s *scheduler) report(peer string) farmwire.QueueReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	slots := s.slots
	owned := func(l lease) bool {
		return peer == "" || strings.HasPrefix(l.key.caller, peer+"/")
	}
	for _, held := range s.holders {
		switch {
		case owned(held):
		case held.alone():
			slots = 0
		default:
			slots -= held.slots
		}
	}
	describe := func(leases []lease) []farmwire.QueueHolder {
		var described []farmwire.QueueHolder
		for _, l := range leases {
			if !owned(l) {
				continue
			}
			described = append(described, farmwire.QueueHolder{
				RunID: l.key.runID, Worktree: l.request.Worktree, Tier: l.request.Tier, Priority: l.request.Priority,
				Since: l.since, Slots: l.slots, ExpectedSeconds: l.request.ExpectedSeconds, Alone: l.alone(),
			})
		}
		return described
	}
	// A pool that shrank below the other peers' holdings leaves this peer none, never a negative count.
	slots = max(slots, 0)
	report := farmwire.QueueReport{
		Slots: slots, Pool: s.slots, Holders: describe(s.holders), Queued: describe(s.queue), Hold: s.hold, Alone: s.aloneRunLocked(),
	}
	free, err := s.ram.gauge.freeMB()
	var size int64
	if err == nil {
		size, err = s.ram.gauge.sizeMB()
	}
	if err == nil {
		report.RAMRootMB, report.RAMRootFreeMB = size, free
	}
	return report
}
