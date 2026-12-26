// farmshare.go shows the farm's share of a WSL machine's threads in `lym farm watch`.
// It has the farm window's keys change that share.

package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
)

// farmShare is the part of the farm's view that shows the farm's share.
// It is safe for concurrent use.
type farmShare struct {
	dirs peerengine.Dirs
	// wake holds a signal once the share or a key changed what the lines say.
	wake chan struct{}

	mu    sync.Mutex
	meter *farmserve.SliceMeter
	// keys is nil while the view takes no keys.
	keys *farmserve.ShareKeys
}

// startFarmShare follows the farm's share until ctx ends.
// With takeKeys it also takes the keys pressed on standard input when that is a terminal.
// It takes none under a strand, since the count is the operator's to change.
// The returned function gives the terminal back its own mode.
func startFarmShare(ctx context.Context, dirs peerengine.Dirs, takeKeys bool) (*farmShare, func(), error) {
	meter, err := farmserve.NewSliceMeter()
	if err != nil {
		return nil, nil, err
	}
	share := &farmShare{dirs: dirs, wake: make(chan struct{}, 1), meter: meter}
	// With no watch the view follows a change at its next poll.
	if watcher, err := fswatch.Watch(filepath.Dir(dirs.RecordPath()),
		filepath.Base(dirs.RecordPath()), filepath.Base(dirs.HostSharePath())); err == nil {
		context.AfterFunc(ctx, func() { _ = watcher.Close() })
		go func() {
			for range watcher.Events() {
				share.signal()
			}
		}()
	}
	restore := func() {}
	if takeKeys && os.Getenv(agentname.StrandNameEnv) == "" {
		if back, ok := readKeysSingly(os.Stdin); ok {
			restore = back
			share.keys = &farmserve.ShareKeys{}
			go share.readKeys(os.Stdin)
		}
	}
	return share, restore, nil
}

// signal has the view drawn anew.
func (s *farmShare) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// lines returns the lines of the share at now, for a farm in status.
func (s *farmShare) lines(status farmserve.PeerStatus, now time.Time) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	view, err := peerengine.ReadShareView(s.dirs, now)
	if err != nil {
		return []string{"The farm's share of the threads cannot be read: " + err.Error()}
	}
	return farmserve.ShareLines(view, s.meter.Read(now), status, s.keys)
}

// readKeys takes the keys pressed on terminal until it closes.
func (s *farmShare) readKeys(terminal *os.File) {
	pressed := make([]byte, 64)
	for {
		count, err := terminal.Read(pressed)
		for _, key := range pressed[:count] {
			s.press(key, time.Now())
		}
		if err != nil {
			return
		}
	}
}

// press takes one key, and stores the count it chooses.
func (s *farmShare) press(key byte, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.signal()
	view, err := peerengine.ReadShareView(s.dirs, now)
	if err != nil {
		return
	}
	count, chosen := s.keys.Press(key, len(view.Machine))
	if !chosen {
		return
	}
	record, _, err := peerengine.SetGaming(s.dirs, peerengine.GamingChange{Threads: &count}, now, peerengine.HasFarmUser())
	if err != nil {
		s.keys.Note = "The count was not changed: " + err.Error()
		return
	}
	s.keys.Note = peerengine.ThreadsNote(count, record)
}
