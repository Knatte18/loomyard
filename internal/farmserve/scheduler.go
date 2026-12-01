// scheduler.go holds the farm's lease queue: which runs hold its slots, which wait for them, and in what order.

package farmserve

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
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
	// slots is the request's slot count within the farm's.
	slots int
	// since is when a queued request arrived, or when a granted run was granted.
	since  time.Time
	answer func(farmwire.LeaseAnswer)
}

// scheduler hands out the farm's slots to the runs of every caller, a higher priority first and then by arrival.
// It is safe for concurrent use.
type scheduler struct {
	slots  int
	freeMB func() (int64, error)
	now    func() time.Time

	mu sync.Mutex
	// queue holds the waiting requests in the order they are granted.
	queue   []lease
	holders []lease
	// watchers are signalled when the holders or the queue change.
	watchers map[chan struct{}]bool
	// idle is made once the scheduler drains, and closed once no run holds slots after that; nil while it does not drain.
	idle       chan struct{}
	idleClosed bool
}

// drainRefusal is the refusal of every request a draining scheduler answers.
const drainRefusal = "the farm server is draining: it ends once its active runs do, " +
	"since a farm server of another handshake version starts on the farm machine; " +
	"way forward: a later run takes the new server once it has connected"

// newScheduler returns a scheduler of slots slots.
// freeMB yields the free space of the directory the runs work in, and now the time a report names.
func newScheduler(slots int, freeMB func() (int64, error), now func() time.Time) *scheduler {
	return &scheduler{slots: slots, freeMB: freeMB, now: now, watchers: map[chan struct{}]bool{}}
}

// request queues caller's request and grants it once it is first in the queue and enough slots are free.
// A count of 0, or above the farm's, asks for every slot.
// answer is called once, with the grant or the refusal, unless the request is cancelled while it waits.
// It is called outside the scheduler's lock, on the goroutine whose call decided it, so it must not block.
func (s *scheduler) request(caller string, request farmwire.LeaseRequest, answer func(farmwire.LeaseAnswer)) {
	slots := request.Slots
	if slots <= 0 || slots > s.slots {
		slots = s.slots
	}
	s.mu.Lock()
	at := slices.IndexFunc(s.queue, func(queued lease) bool { return queued.request.Priority < request.Priority })
	if at < 0 {
		at = len(s.queue)
	}
	s.queue = slices.Insert(s.queue, at, lease{
		key: leaseKey{caller, request.RunID}, request: request, slots: slots, since: s.now(), answer: answer,
	})
	s.mu.Unlock()
	s.grant()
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
func (s *scheduler) release(caller string, runID uint32) {
	key := leaseKey{caller, runID}
	s.mu.Lock()
	s.holders = slices.DeleteFunc(s.holders, func(held lease) bool { return held.key == key })
	s.mu.Unlock()
	s.grant()
}

// grant answers the requests at the head of the queue for as long as the head's slots are free.
// It then signals the watchers.
func (s *scheduler) grant() {
	var answers []func()
	s.mu.Lock()
	free := s.slots
	for _, held := range s.holders {
		free -= held.slots
	}
	// A draining scheduler refuses the whole queue, whatever slots each request asks for.
	for len(s.queue) > 0 && (s.idle != nil || s.queue[0].slots <= free) {
		head := s.queue[0]
		s.queue = s.queue[1:]
		answer := farmwire.LeaseAnswer{RunID: head.key.runID, Refusal: s.refusal()}
		if answer.Refusal == "" {
			answer.Granted, answer.Slots = true, head.slots
			free -= head.slots
			head.since = s.now()
			s.holders = append(s.holders, head)
		}
		answers = append(answers, func() { head.answer(answer) })
	}
	if s.idle != nil && !s.idleClosed && len(s.holders) == 0 {
		close(s.idle)
		s.idleClosed = true
	}
	for watcher := range s.watchers {
		select {
		case watcher <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()
	for _, answer := range answers {
		answer()
	}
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

// refusal returns why no run can be granted now, and "" when one can.
// The caller holds mu.
func (s *scheduler) refusal() string {
	if s.idle != nil {
		return drainRefusal
	}
	free, err := s.freeMB()
	if err != nil {
		return fmt.Sprintf("the farm has no usable RAM root: %v; "+
			"way forward: start the farm from its shortcut, which runs the server as root", err)
	}
	if free < minFreeMB {
		return fmt.Sprintf("busy: the farm's RAM root has %d MB free, under %d MB; "+
			"way forward: remove the `%s` and `%s` directories in the RAM root",
			free, minFreeMB, lymdirs.FarmGoCacheDirName, lymdirs.FarmGoModCacheDirName)
	}
	return ""
}

// watch returns a channel that holds a signal once the holders or the queue changed since it was last received,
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

// report returns the farm's slot count, the runs that hold slots and the requests that wait, in grant order.
func (s *scheduler) report() farmwire.QueueReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	describe := func(leases []lease) []farmwire.QueueHolder {
		var described []farmwire.QueueHolder
		for _, l := range leases {
			described = append(described, farmwire.QueueHolder{
				RunID: l.key.runID, Worktree: l.request.Worktree, Tier: l.request.Tier, Priority: l.request.Priority,
				Since: l.since, Slots: l.slots, ExpectedSeconds: l.request.ExpectedSeconds,
			})
		}
		return described
	}
	return farmwire.QueueReport{Slots: s.slots, Holders: describe(s.holders), Queued: describe(s.queue)}
}
