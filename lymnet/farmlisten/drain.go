// drain.go holds the listener's drain: the wait for its cause, the gate calls it counts and what it turns down.

package farmlisten

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/filewatch"
	"github.com/Knatte18/lymnet/netlog"
)

// The drain wait's first period, the ceiling it doubles to while the listener does not drain,
// and the least time between two of its reads.
const (
	drainWaitBase    = time.Second
	drainWaitCeiling = 8 * time.Second
	drainWaitFloor   = time.Second
)

// TestWaitEnv names the environment value that replaces each wait for a listener's drain with one duration.
// The value is a Go duration such as 2s,
// and a positive one below a second counts as a second.
// It is meant for tests:
// a listener started with it, and a wait for its drain, keep one short period instead of backing off.
const TestWaitEnv = "LYM_FARM_TEST_WAIT"

// TestWait returns the positive duration TestWaitEnv holds, and 0 when it holds none.
// A positive duration below one second is warned about and returned as one second.
// A value that is not a positive duration is warned about and counts as none.
func TestWait() time.Duration {
	value := os.Getenv(TestWaitEnv)
	if value == "" {
		return 0
	}
	wait, err := time.ParseDuration(value)
	if err != nil || wait <= 0 {
		netlog.Warn("farmlisten: the test wait is not a positive duration, so the production waits stand",
			"env", TestWaitEnv, "value", value)
		return 0
	}
	if wait < drainWaitFloor {
		netlog.Warn("farmlisten: the test wait is below the floor, so the floor stands",
			"env", TestWaitEnv, "value", value, "floor", drainWaitFloor)
		return drainWaitFloor
	}
	return wait
}

// clientPhase is how far a gate call's run has come.
type clientPhase int

const (
	// clientLeasing waits for its grant, or holds one with no run under way.
	clientLeasing clientPhase = iota
	// clientUploading has sent its run request and not yet the whole tree.
	clientUploading
	// clientUploaded has sent the whole tree, so the farm may run it.
	clientUploaded
)

// drainWhen reads draining until it reports true, then drains the listener.
// It calls stop once no run is active and no release install is under way.
// It reads on a wait that doubles from a second to eight while draining reports false.
// A change to one of the drain files brings the next read sooner, though never within a second of the previous one.
// A positive opts.DrainWait replaces the first wait and the ceiling alike, and one below a second counts as a second.
// It returns when ctx ends, and spawns nothing.
func (h *hub) drainWhen(ctx context.Context, draining func() (bool, string), stop context.CancelFunc) {
	after := h.opts.DrainAfter
	if after == nil {
		after = time.After
	}
	base, ceiling := drainWaitBase, drainWaitCeiling
	if h.opts.DrainWait > 0 {
		base = max(h.opts.DrainWait, drainWaitFloor)
		ceiling = base
	}
	changed, unwatch := watchDrainFiles(h.opts.DrainFiles)
	defer unwatch()
	wait := base
	for {
		floor := after(drainWaitFloor)
		select {
		case <-ctx.Done():
			return
		case <-after(wait):
			wait = min(2*wait, ceiling)
		case <-changed:
			wait = base
			select {
			case <-ctx.Done():
				return
			case <-floor:
			}
		}
		drains, cause := draining()
		if !drains {
			continue
		}
		netlog.Info("farmlisten: the listener drains", "cause", cause)
		for _, client := range h.startDrain(cause) {
			client.refuse(h.drainRefusal())
		}
		select {
		case <-h.idle:
		case <-ctx.Done():
		}
		h.awaitInstall()
		stop()
		return
	}
}

// watchDrainFiles returns a channel that holds a signal once one of files was written, replaced or removed,
// and the function that ends the watch.
// A directory that cannot be watched is left out.
func watchDrainFiles(files []string) (<-chan struct{}, func()) {
	names := map[string][]string{}
	for _, file := range files {
		dir := filepath.Dir(file)
		names[dir] = append(names[dir], filepath.Base(file))
	}
	changed := make(chan struct{}, 1)
	var forwarding sync.WaitGroup
	var watchers []*filewatch.Watcher
	for dir, base := range names {
		watcher, err := filewatch.Watch(dir, base...)
		if err != nil {
			netlog.Debug("farmlisten: a directory is not watched, so the drain waits on its timer", "dir", dir, "err", err)
			continue
		}
		watchers = append(watchers, watcher)
		forwarding.Go(func() {
			for range watcher.Events() {
				select {
				case changed <- struct{}{}:
				default:
				}
			}
		})
	}
	return changed, func() {
		for _, watcher := range watchers {
			if err := watcher.Close(); err != nil {
				netlog.Debug("farmlisten: a watch did not close", "err", err)
			}
		}
		forwarding.Wait()
	}
}

// startDrain records the drain and its cause, after which no lease is admitted.
// It stops counting every call whose tree has not ended and returns them, for the caller to refuse.
func (h *hub) startDrain(cause string) []*socketClient {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.beginDraining(errors.New("the farm listener is draining: " + cause))
	var cut []*socketClient
	for client, phase := range h.clients {
		if phase != clientUploaded {
			cut = append(cut, client)
			h.uncount(client)
		}
	}
	h.record.Draining, h.record.DrainCause = true, cause
	h.record.ActiveRuns = h.activeRuns()
	h.writeRecord()
	h.answerHolds()
	if len(h.clients) == 0 {
		close(h.idle)
	}
	return cut
}

// drainRefusal returns why a draining listener turns a lease down.
func (h *hub) drainRefusal() string {
	return context.Cause(h.draining).Error()
}

// closedRefusal returns why the listener starts nothing new, and "" while it may;
// the caller holds mu.
func (h *hub) closedRefusal() string {
	switch {
	case h.draining.Err() != nil:
		return h.drainRefusal()
	case h.holds > 0:
		return holdRefusal
	}
	return ""
}

// admit counts client's lease on the farm of peer and returns "", or returns why the listener turns it down.
func (h *hub) admit(client *socketClient, peer string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if refusal := h.closedRefusal(); refusal != "" {
		return refusal
	}
	h.clients[client] = clientLeasing
	if client.link = h.linkOf(peer); client.link != nil {
		client.link.record.Calls++
		h.writeRecord()
	}
	return ""
}

// uncount stops counting client, which is counted;
// the caller holds mu and writes the record.
func (h *hub) uncount(client *socketClient) {
	delete(h.clients, client)
	if client.link != nil {
		client.link.record.Calls--
	}
}

// startRelaying counts client's run as active and returns "", or returns why the listener turns the run down.
func (h *hub) startRelaying(client *socketClient) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if refusal := h.closedRefusal(); refusal != "" {
		return refusal
	}
	h.clients[client] = clientUploading
	h.record.ActiveRuns = h.activeRuns()
	h.writeRecord()
	return ""
}

// uploaded marks client's tree as ended, so a drain waits for its run.
// It reports false when a drain has already turned the client down.
func (h *hub) uploaded(client *socketClient) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, counted := h.clients[client]; !counted {
		return false
	}
	h.clients[client] = clientUploaded
	return true
}

// runEnded marks client's run as over, so client holds its grant with no run until it sends another.
// A client a drain has turned down stays uncounted.
func (h *hub) runEnded(client *socketClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, counted := h.clients[client]; !counted {
		return
	}
	h.clients[client] = clientLeasing
	h.record.ActiveRuns = h.activeRuns()
	h.writeRecord()
	h.answerHolds()
}

// leave stops counting client;
// later calls do nothing.
func (h *hub) leave(client *socketClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, counted := h.clients[client]; !counted {
		return
	}
	h.uncount(client)
	h.record.ActiveRuns = h.activeRuns()
	h.writeRecord()
	h.answerHolds()
	if h.draining.Err() != nil && len(h.clients) == 0 {
		close(h.idle)
	}
}

// activeRuns returns how many counted calls have sent their run request;
// the caller holds mu.
func (h *hub) activeRuns() int {
	active := 0
	for _, phase := range h.clients {
		if phase != clientLeasing {
			active++
		}
	}
	return active
}
