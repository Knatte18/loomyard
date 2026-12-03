// drain.go holds the listener's drain: the wait for its cause, the gate calls it counts and what it turns down.

package farmlisten

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/logger"
)

// The drain wait's first period and the ceiling it doubles to while the listener does not drain.
const (
	drainWaitBase    = time.Second
	drainWaitCeiling = 8 * time.Second
)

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

// drainWhen reads draining until it reports true, then drains the listener and calls stop once no run is active.
// It reads on a wait that doubles while draining reports false.
// A change to one of the drain files brings the next read sooner, though never within a second of the previous one.
// It returns when ctx ends, and spawns nothing.
func (h *hub) drainWhen(ctx context.Context, draining func() (bool, string), stop context.CancelFunc) {
	after := h.opts.DrainAfter
	if after == nil {
		after = time.After
	}
	changed, unwatch := watchDrainFiles(h.opts.DrainFiles)
	defer unwatch()
	wait := drainWaitBase
	for {
		floor := after(drainWaitBase)
		select {
		case <-ctx.Done():
			return
		case <-after(wait):
			wait = min(2*wait, drainWaitCeiling)
		case <-changed:
			wait = drainWaitBase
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
		logger.Info("farmlisten: the listener drains", "cause", cause)
		for _, client := range h.startDrain(cause) {
			client.refuse(h.drainRefusal())
		}
		select {
		case <-h.idle:
		case <-ctx.Done():
		}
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
	var watchers []*fswatch.Watcher
	for dir, base := range names {
		watcher, err := fswatch.Watch(dir, base...)
		if err != nil {
			logger.Debug("farmlisten: a directory is not watched, so the drain waits on its timer", "dir", dir, "err", err)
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
				logger.Debug("farmlisten: a watch did not close", "err", err)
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
			delete(h.clients, client)
		}
	}
	h.record.Draining, h.record.DrainCause = true, cause
	h.record.ActiveRuns = h.activeRuns()
	h.writeRecord()
	if len(h.clients) == 0 {
		close(h.idle)
	}
	return cut
}

// drainRefusal returns why a draining listener turns a lease down.
func (h *hub) drainRefusal() string {
	return context.Cause(h.draining).Error()
}

// admit counts client's lease, and reports false when the listener drains.
func (h *hub) admit(client *socketClient) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.draining.Err() != nil {
		return false
	}
	h.clients[client] = clientLeasing
	return true
}

// startRelaying counts client's run as active, and reports false when a drain has turned the client down.
func (h *hub) startRelaying(client *socketClient) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, counted := h.clients[client]; !counted {
		return false
	}
	h.clients[client] = clientUploading
	h.record.ActiveRuns = h.activeRuns()
	h.writeRecord()
	return true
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
}

// leave stops counting client; later calls do nothing.
func (h *hub) leave(client *socketClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	phase, counted := h.clients[client]
	if !counted {
		return
	}
	delete(h.clients, client)
	if phase != clientLeasing {
		h.record.ActiveRuns = h.activeRuns()
		h.writeRecord()
	}
	if h.draining.Err() != nil && len(h.clients) == 0 {
		close(h.idle)
	}
}

// activeRuns returns how many counted calls have sent their run request; the caller holds mu.
func (h *hub) activeRuns() int {
	active := 0
	for _, phase := range h.clients {
		if phase != clientLeasing {
			active++
		}
	}
	return active
}
