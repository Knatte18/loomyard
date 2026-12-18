// scheduler.go holds the farm's lease queue: which runs hold its slots, which wait for them, and in what order.
// It also starts live trims of the RAM root's caches, and holds new grants back while the caches wait for a trim.

package farmserve

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
)

// minFreeMB is the free space in MB the RAM root must have before a run is granted.
const minFreeMB = 4096

// leaseKey names one lease: the connection that asked for it and the run id picked there.
type leaseKey struct {
	caller string
	runID  uint32
}

// lease is one request, queued or granted.
type lease struct {
	key     leaseKey
	request farmwire.LeaseRequest
	// slots is the request's slot count within the farm's and its peer's cap.
	slots int
	// numbers are the numbers of the slots a granted run holds, from 1; nil while the request waits.
	numbers []int
	// share is the peer the request is for; the zero share has no cap.
	share peerShare
	// since is when a queued request arrived, or when a granted run was granted.
	since  time.Time
	answer func(farmwire.LeaseAnswer)
}

// rootPressure is how the RAM root's caches weigh on a grant.
type rootPressure struct {
	// hold is why the grant must wait for a trim, "" when it need not.
	hold string
	// pastMark says the caches have passed their low mark, so a live trim is due.
	pastMark bool
}

// rootGauge is the RAM root as the scheduler weighs it before a grant.
type rootGauge interface {
	// pressure returns how the root's caches weigh on a grant.
	// An error says the farm has no usable RAM root.
	pressure() (rootPressure, error)
	// trim removes the caches' least recently used items, down to the trim's target.
	trim()
	// trimLive removes, down to the trim's target, the least recently used items a running run survives losing.
	// It removes only those no run used since since, the grant of the oldest run that holds slots.
	trimLive(since time.Time)
	// freeMB returns the root's free space in MB.
	freeMB() (int64, error)
}

// scheduler hands out the farm's slots to the runs of every caller, a higher priority first and then by arrival.
// Before a grant it weighs the RAM root.
// Caches past their low mark start a live trim beside the runs, at most one per change of the runs that hold slots.
// Caches over their bound, or free space under its floor, hold every new grant;
// a live trim that brings the caches back under their bound lifts the hold.
// Otherwise the hold lasts until no run holds slots;
// a trim then runs, and only free space still under its floor refuses the request, as busy.
// It is safe for concurrent use.
type scheduler struct {
	root rootGauge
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
	// trimming is set while a trim runs.
	// trimmed is set once a trim ran, until the next weighing of the queue's head.
	trimming, trimmed bool
	// liveTrimming is set while a live trim runs, which holds no grant.
	// liveTrimSpent is set once a live trim starts, until a run is granted slots or releases them.
	liveTrimming, liveTrimSpent bool
	// watchers are signalled when the holders, the queue or the hold change.
	watchers map[chan struct{}]bool
	// idle is made once the scheduler drains, and closed once no run holds slots after that; nil while it does not drain.
	idle       chan struct{}
	idleClosed bool
	// update names the update every new grant waits for, "" while none is pending.
	// updateIdle is closed once no run holds slots while update is set; nil once closed and while none is pending.
	update     string
	updateIdle chan struct{}
}

// drainRefusal is the refusal of every request a draining scheduler answers.
const drainRefusal = "the farm server is draining: it ends once its active runs do, " +
	"since a farm server of another handshake version starts on the farm machine; " +
	"way forward: a later run takes the new server once it has connected"

// newScheduler returns a scheduler of slots slots, which weighs root before a grant.
// now tells the time a report names.
func newScheduler(slots int, root rootGauge, now func() time.Time) *scheduler {
	return &scheduler{
		slots: slots, root: root, now: now, watchers: map[chan struct{}]bool{},
		background: func(trim func()) { go trim() },
	}
}

// request queues caller's request and grants it once it is first in the queue and enough slots are free.
// Its slot count is clipped to the pool and share's cap, as leaseSlots words it.
// A request waits while its peer's granted slots plus its own would pass the cap.
// Later requests of other peers go by it.
// answer is called once, with the grant or the refusal, unless the request is cancelled while it waits.
// It is called outside the scheduler's lock, on the goroutine whose call decided it, so it must not block.
// A trim the request waits for may run on the calling goroutine.
func (s *scheduler) request(caller string, share peerShare, request farmwire.LeaseRequest, answer func(farmwire.LeaseAnswer)) {
	s.mu.Lock()
	slots := leaseSlots(request, share, s.slots)
	at := slices.IndexFunc(s.queue, func(queued lease) bool { return queued.request.Priority < request.Priority })
	if at < 0 {
		at = len(s.queue)
	}
	s.queue = slices.Insert(s.queue, at, lease{
		key: leaseKey{caller, request.RunID}, request: request, slots: slots, share: share, since: s.now(), answer: answer,
	})
	s.mu.Unlock()
	s.grant()
}

// leaseSlots returns the slots request takes from a pool of pool slots under share's cap.
// A count of 0, or above the pool, asks for the whole pool, and a count above the cap is clipped to it.
// A request always asks for at least one slot, so it waits on an empty pool instead of being granted with none.
func leaseSlots(request farmwire.LeaseRequest, share peerShare, pool int) int {
	slots := request.Slots
	if slots <= 0 || slots > pool {
		slots = pool
	}
	if share.slots > 0 {
		slots = min(slots, share.slots)
	}
	return max(slots, 1)
}

// resize makes pool the farm's slot count and share the cap of every queued request of share's peer.
// It then grants what fits.
// The zero share changes no peer's cap.
// Each queued request's count is clipped again, so none waits for more slots than the pool or its cap holds,
// and a request queued under a cap an approval has since raised takes the raised cap.
// Granted runs keep their slots: a pool that shrinks below them grants nothing new until enough of them end.
// A trim the queue waits for may run on the calling goroutine.
func (s *scheduler) resize(pool int, share peerShare) {
	s.mu.Lock()
	changed := pool != s.slots
	s.slots = pool
	for at := range s.queue {
		queued := &s.queue[at]
		if share.name != "" && queued.share.name == share.name && queued.share != share {
			queued.share, changed = share, true
		}
		queued.slots = leaseSlots(queued.request, queued.share, pool)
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
	s.queue = slices.DeleteFunc(s.queue, func(queued lease) bool { return queued.key == key })
	s.mu.Unlock()
	s.release(caller, runID)
}

// release frees the slots of caller's granted run runID and grants what then fits.
// A run that holds none is left alone.
// A trim the queue waits for may run on the calling goroutine.
func (s *scheduler) release(caller string, runID uint32) {
	key := leaseKey{caller, runID}
	s.mu.Lock()
	held := len(s.holders)
	s.holders = slices.DeleteFunc(s.holders, func(held lease) bool { return held.key == key })
	if len(s.holders) != held {
		s.liveTrimSpent = false
	}
	s.mu.Unlock()
	s.grant()
}

// grant answers the requests at the head of the queue for as long as the head's slots are free.
// A live trim the weighing starts runs in the background.
// A head held for a trim stays queued; once no run holds slots, the trim runs on the calling goroutine,
// and the queue is weighed again.
func (s *scheduler) grant() {
	for {
		pass := s.grantHeads(s.measure())
		if pass.liveTrim {
			s.background(func() { s.runLiveTrim(pass.liveSince) })
		}
		if pass.trim {
			s.root.trim()
			s.mu.Lock()
			s.trimming, s.trimmed = false, true
			s.mu.Unlock()
		}
		if !pass.trim && !pass.again {
			return
		}
	}
}

// runLiveTrim trims, live, what no run used since since, then weighs the queue again:
// a live trim that brought the caches back under their bound lifts the hold before the runs end.
func (s *scheduler) runLiveTrim(since time.Time) {
	s.root.trimLive(since)
	s.mu.Lock()
	s.liveTrimming = false
	s.mu.Unlock()
	s.grant()
}

// grantPass is what one pass of grantHeads leaves its caller to do.
type grantPass struct {
	// trim says the caller is to run a trim, which the pass has marked as running.
	trim bool
	// liveTrim says the caller is to start a live trim of what no run used since liveSince, marked as running.
	liveTrim  bool
	liveSince time.Time
	// again says the queue's head needed a measurement the pass was not given, so the caller measures again.
	again bool
}

// measurement is the RAM root's pressure as measure read it.
type measurement struct {
	pressure rootPressure
	err      error
	// taken is whether the pressure was read; pressure and err are set only then.
	taken bool
}

// measure reads the RAM root's pressure when a weighing of the next request needs it:
// the scheduler does not drain or trim, and the slots of the first request within its peer's cap are free.
// The root's caches are walked, so it never runs under the lock.
func (s *scheduler) measure() measurement {
	s.mu.Lock()
	free := s.slots
	for _, held := range s.holders {
		free -= held.slots
	}
	next := s.nextLocked()
	needed := next >= 0 && s.idle == nil && s.update == "" && !s.trimming && s.queue[next].slots <= free
	s.mu.Unlock()
	if !needed {
		return measurement{}
	}
	pressure, err := s.root.pressure()
	return measurement{pressure: pressure, err: err, taken: true}
}

// nextLocked returns the index of the queued request the next grant considers, or -1 when there is none.
// A draining scheduler considers the head, since it refuses the whole queue.
// Otherwise it is the first request whose peer's granted slots plus its own stay within the peer's cap.
// The caller holds mu.
func (s *scheduler) nextLocked() int {
	if s.idle != nil {
		if len(s.queue) > 0 {
			return 0
		}
		return -1
	}
	return slices.IndexFunc(s.queue, s.withinCapLocked)
}

// withinCapLocked reports whether granting queued keeps its peer's granted slots within the peer's cap.
// A request of the zero share has no cap.
// The caller holds mu.
func (s *scheduler) withinCapLocked(queued lease) bool {
	if queued.share.slots == 0 {
		return true
	}
	return s.peerSlotsLocked(queued.share.name)+queued.slots <= queued.share.slots
}

// peerSlots returns the slots the granted runs of the peer named name hold together.
func (s *scheduler) peerSlots(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peerSlotsLocked(name)
}

// peerSlotsLocked is peerSlots for a caller that holds mu.
func (s *scheduler) peerSlotsLocked(name string) int {
	granted := 0
	for _, held := range s.holders {
		if held.share.name == name {
			granted += held.slots
		}
	}
	return granted
}

// grantHeads answers the requests that grant answers in one pass, and signals the watchers.
// A request whose peer is at its cap waits without holding back the requests of other peers;
// any other request whose slots are not free holds back every request behind it.
// measured is the root's pressure, read before the pass.
// It returns what the caller is to do next: run a trim, start a live trim or measure again.
// Caches past their low mark start a live trim, unless one runs or a trim starts.
// None starts again until a run is granted slots or releases them after the last one started.
// A pending update answers nothing: it holds the queue, and is told once no run holds slots.
func (s *scheduler) grantHeads(measured measurement) (pass grantPass) {
	var answers []func()
	s.mu.Lock()
	if s.update != "" && s.idle == nil {
		s.hold = s.update
		if len(s.holders) == 0 && s.updateIdle != nil {
			close(s.updateIdle)
			s.updateIdle = nil
		}
		s.signalWatchersLocked()
		s.mu.Unlock()
		return grantPass{}
	}
	free := s.slots
	for _, held := range s.holders {
		free -= held.slots
	}
	var verdict admission
	weighed := false
	// A draining scheduler refuses the whole queue, whatever slots each request asks for.
	for {
		next := s.nextLocked()
		if next < 0 || (s.idle == nil && s.queue[next].slots > free) {
			break
		}
		if !weighed {
			// A weighing that a drain or a running trim answers needs no pressure.
			if !measured.taken && s.idle == nil && !s.trimming {
				pass.again = true
				break
			}
			verdict, weighed = s.weigh(measured), true
		}
		if verdict.hold != "" {
			break
		}
		head := s.queue[next]
		s.queue = slices.Delete(s.queue, next, next+1)
		answer := farmwire.LeaseAnswer{RunID: head.key.runID, Refusal: verdict.refusal}
		if answer.Refusal == "" {
			answer.Granted, answer.Slots = true, head.slots
			free -= head.slots
			head.since, head.numbers = s.now(), s.freeNumbersLocked(head.slots)
			s.holders = append(s.holders, head)
			s.liveTrimSpent = false
		}
		answers = append(answers, func() { head.answer(answer) })
	}
	switch {
	case verdict.hold != "":
		s.hold = verdict.hold
		// A trim may remove what a live trim walks, so it waits for the live trim to end.
		pass.trim = len(s.holders) == 0 && !s.trimming && !s.liveTrimming
		s.trimming = s.trimming || pass.trim
	case (weighed || len(s.queue) == 0) && !s.trimming:
		s.hold = ""
		// A trim's mark lasts only for the queue the trim ran for.
		if len(s.queue) == 0 {
			s.trimmed = false
		}
	}
	if measured.taken && measured.err == nil && measured.pressure.pastMark && !s.liveTrimming && !s.liveTrimSpent && !s.trimming {
		pass.liveTrim, s.liveTrimming, s.liveTrimSpent = true, true, true
		pass.liveSince = s.now()
		for _, held := range s.holders {
			if held.since.Before(pass.liveSince) {
				pass.liveSince = held.since
			}
		}
	}
	if s.idle != nil && !s.idleClosed && len(s.holders) == 0 {
		close(s.idle)
		s.idleClosed = true
	}
	s.signalWatchersLocked()
	s.mu.Unlock()
	for _, answer := range answers {
		answer()
	}
	return pass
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

// holdForUpdate holds every new grant for the update reason names, which the queue report names as its hold.
// The granted runs go on.
// It returns a channel that is closed once no run holds slots.
func (s *scheduler) holdForUpdate(reason string) <-chan struct{} {
	idle := make(chan struct{})
	s.mu.Lock()
	s.update, s.updateIdle = reason, idle
	s.mu.Unlock()
	s.grant()
	return idle
}

// endUpdateHold lifts the hold of a pending update and grants what then fits.
func (s *scheduler) endUpdateHold() {
	s.mu.Lock()
	s.update, s.updateIdle, s.hold = "", nil, ""
	s.mu.Unlock()
	s.grant()
}

// draining reports whether the scheduler drains.
func (s *scheduler) draining() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.idle != nil
}

// admission is how the head of the queue is answered: held for a trim, refused, or granted when both are empty.
type admission struct {
	hold, refusal string
}

// weigh returns how the head of the queue is answered now, by the root's pressure as measured gives it.
// The caller holds mu.
// A drain refuses it, and so does a RAM root that cannot be read.
// Caches over their bound, or free space under its floor, hold it for a live trim or a trim.
// Right after a trim, only free space still under its floor refuses it, as busy.
func (s *scheduler) weigh(measured measurement) admission {
	if s.idle != nil {
		return admission{refusal: drainRefusal}
	}
	if s.trimming {
		return admission{hold: s.hold}
	}
	trimmed := s.trimmed
	s.trimmed = false
	switch {
	case measured.err != nil:
		return admission{refusal: noRootRefusal(measured.err, s.ownUser)}
	case measured.pressure.hold == "":
		return admission{}
	case !trimmed:
		return admission{hold: "trim: " + measured.pressure.hold +
			"; new runs wait for a trim to lift it, a live one beside the runs or a full one once the active runs end"}
	}
	free, err := s.root.freeMB()
	if err != nil {
		return admission{refusal: noRootRefusal(err, s.ownUser)}
	}
	if free < minFreeMB {
		stuck := fmt.Sprintf("remove the cache directories `%s` of each peer under `%s` in the RAM root",
			strings.Join(languageCacheDirNames(), "`, `"), netdirs.FarmPeersDirName)
		// An own-user server's RAM root is in its own mount namespace, so its operator reaches nothing there.
		if s.ownUser {
			stuck = "end the farm server on that machine, then run `lym machine start` there, which starts it with an empty RAM root"
		}
		return admission{refusal: fmt.Sprintf("busy: the farm's RAM root has %d MB free after a trim, under %d MB; "+
			"way forward: a later run is granted once the farm's other runs free their space; when it stays busy, %s",
			free, minFreeMB, stuck)}
	}
	return admission{}
}

// noRootRefusal returns the refusal of a farm whose RAM root cannot be read, err saying why.
// ownUser says the farm serves as the operator's own user.
func noRootRefusal(err error, ownUser bool) string {
	forward := "run `lym peer start` in the farm machine's distribution, then run " + netdirs.WindowsSetupScriptName +
		" it prints as administrator, which mounts the RAM root for the farm user, " +
		"stop the farm's server as the farm user there, then run `lym gate farm start` on the hub's machine"
	if ownUser {
		forward = "end the farm server on that machine, then run `lym machine start` there"
	}
	return fmt.Sprintf("the farm has no usable RAM root: %v; way forward: %s", err, forward)
}

// drain makes the scheduler refuse every queued request and every later one, while its granted runs go on.
// It returns a channel that is closed once no run holds slots.
func (s *scheduler) drain() <-chan struct{} {
	s.mu.Lock()
	if s.idle == nil {
		s.idle = make(chan struct{})
	}
	idle := s.idle
	s.mu.Unlock()
	s.grant()
	return idle
}

// freeMB returns the RAM root's free space in MB.
func (s *scheduler) freeMB() (int64, error) {
	return s.root.freeMB()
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

// report returns the slot count, the runs that hold slots, the requests that wait, in grant order,
// and the trim new grants wait for.
// With a peer it keeps the entries of callers whose key starts with `<peer>/`,
// and its slot count is the farm's less the slots other peers' runs hold.
// With an empty peer it returns the whole farm: every holder and request, and the farm's slot count.
// The hold and the farm's pool are reported whatever the peer.
func (s *scheduler) report(peer string) farmwire.QueueReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	slots := s.slots
	owned := func(l lease) bool {
		return peer == "" || strings.HasPrefix(l.key.caller, peer+"/")
	}
	for _, held := range s.holders {
		if !owned(held) {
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
				Since: l.since, Slots: l.slots, ExpectedSeconds: l.request.ExpectedSeconds,
			})
		}
		return described
	}
	// A pool that shrank below the other peers' holdings leaves this peer none, never a negative count.
	slots = max(slots, 0)
	return farmwire.QueueReport{Slots: slots, Pool: s.slots, Holders: describe(s.holders), Queued: describe(s.queue), Hold: s.hold}
}
