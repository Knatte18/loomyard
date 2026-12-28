// Package filewatch is the one owner of file watches, for this module and for the programs that import it.
// It delivers the changes to the entries of one directory as they happen.
// It coalesces nothing: one filesystem change is one event.
// An error the platform reports while watching is dropped, so polling is needed as well to cover a lost event.
package filewatch

import (
	"path/filepath"
	"sync"

	"github.com/fsnotify/fsnotify"
)

// Event is one change to an entry of the watched directory.
type Event struct {
	// Name is the entry's base name.
	Name string
	// Op is "create", "write", "rename" or "remove".
	Op string
}

// Watcher delivers the events of one watched directory.
// It is safe for concurrent use.
type Watcher struct {
	watcher   *fsnotify.Watcher
	events    chan Event
	removed   chan struct{}
	done      chan struct{}
	finished  chan struct{}
	closeOnce sync.Once
	closeErr  error
}

// Watch watches the directory dir.
// Its Events channel delivers one Event per create, write, rename or remove of an entry whose base name is in names.
// When names is empty, it delivers the event of any entry.
func Watch(dir string, names ...string) (*Watcher, error) {
	inner, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	if err := inner.Add(dir); err != nil {
		_ = inner.Close()
		return nil, err
	}
	wanted := make(map[string]struct{}, len(names))
	for _, name := range names {
		wanted[name] = struct{}{}
	}
	w := &Watcher{
		watcher:  inner,
		events:   make(chan Event),
		removed:  make(chan struct{}),
		done:     make(chan struct{}),
		finished: make(chan struct{}),
	}
	go w.forward(filepath.Clean(dir), wanted)
	return w, nil
}

// Events returns the channel of matching events, closed by Close.
func (w *Watcher) Events() <-chan Event {
	return w.events
}

// Removed returns a channel that is closed once the watched directory itself is removed or renamed.
// Every event before that has then been received from Events, and none follows, also when the directory is made again.
// The watcher still holds its platform resources until Close.
func (w *Watcher) Removed() <-chan struct{} {
	return w.removed
}

// Close stops the watcher, closes the Events channel and returns once no goroutine of the watcher is left.
// It is safe to call more than once and returns the first call's result.
func (w *Watcher) Close() error {
	w.closeOnce.Do(func() {
		close(w.done)
		w.closeErr = w.watcher.Close()
		<-w.finished
	})
	return w.closeErr
}

// forward delivers on the Events channel each event of an entry whose base name is in wanted,
// or of any entry when wanted is empty, and closes the Removed channel after the event that ends the directory dir.
// It returns when the watcher closes, and then closes the Events channel and finished.
func (w *Watcher) forward(dir string, wanted map[string]struct{}) {
	defer close(w.finished)
	defer close(w.events)
	removed := false
	for {
		select {
		case raw, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			op := operationName(raw.Op)
			if op == "" {
				continue
			}
			name := filepath.Base(raw.Name)
			if _, named := wanted[name]; named || len(wanted) == 0 {
				select {
				case w.events <- Event{Name: name, Op: op}:
				case <-w.done:
					return
				}
			}
			if !removed && raw.Name == dir && (raw.Has(fsnotify.Remove) || raw.Has(fsnotify.Rename)) {
				removed = true
				close(w.removed)
			}
		case _, ok := <-w.watcher.Errors:
			// The error is received so the platform watcher never blocks on it, and is then dropped.
			if !ok {
				return
			}
		case <-w.done:
			return
		}
	}
}

// operationName returns the Event.Op of op, or "" for an operation no event reports.
func operationName(op fsnotify.Op) string {
	switch {
	case op.Has(fsnotify.Create):
		return "create"
	case op.Has(fsnotify.Write):
		return "write"
	case op.Has(fsnotify.Rename):
		return "rename"
	case op.Has(fsnotify.Remove):
		return "remove"
	}
	return ""
}
