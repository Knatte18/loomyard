// lifecycle.go holds the actions in flight and keeps the server's exits waiting on them.

package hubview

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// actionRefusal is an action turned down before its child started, with the status it answers.
type actionRefusal struct {
	status int
	text   string
}

// Error implements error.
func (r *actionRefusal) Error() string {
	return r.text
}

// lifecycle is the one lock under which an action starts and the server decides to close or to exit.
// Nothing holds it while it waits on an action.
// The zero lifecycle is ready to use.
type lifecycle struct {
	mu      sync.Mutex
	closing bool
	// actions holds the note of each action in flight by its key.
	actions map[string]func() string
	// changed is told the notes of the actions in flight whenever they change; nil tells nobody.
	// It runs under the lock, so its calls come in the order of the changes.
	changed func(notes []string)
}

// begin registers the action of key as in flight and returns the call that ends it.
// note describes the action each time it is asked.
// It refuses while the server is closing, and while an action of the same key is in flight.
func (l *lifecycle) begin(key string, note func() string) (end func(), err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closing {
		return nil, &actionRefusal{status: http.StatusConflict, text: fmt.Sprintf(
			"the hub view server is closing, to restart onto its new binary or to stop, once these actions end: %s; "+
				"end each with the end action on its item, or end the process the note names; "+
				"then take this action again once the page refreshes", strings.Join(l.noteLines(), ", "))}
	}
	if running, inFlight := l.actions[key]; inFlight {
		return nil, &actionRefusal{status: http.StatusUnprocessableEntity, text: fmt.Sprintf(
			"%s still runs here; end it with the end action, or end the process the note names, "+
				"or wait for its outcome at the next refresh", running())}
	}
	if l.actions == nil {
		l.actions = map[string]func() string{}
	}
	l.actions[key] = note
	l.tellChanged()
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.actions, key)
		l.tellChanged()
	}, nil
}

// noted tells that the note of an action in flight reads differently now.
func (l *lifecycle) noted() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tellChanged()
}

// tellChanged hands changed the notes, for a caller that holds the lock.
func (l *lifecycle) tellChanged() {
	if l.changed != nil {
		l.changed(l.noteLines())
	}
}

// check marks the server closing on a replaced binary or a stop.
// It answers exit only when no action is in flight and the server is closing or idle.
// An exit leaves the server closing, so no action starts behind it.
func (l *lifecycle) check(replaced, idle, stopped bool) (closing, exit bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if replaced || stopped {
		l.closing = true
	}
	if len(l.actions) == 0 && (l.closing || idle) {
		l.closing = true
		return true, true
	}
	return l.closing, false
}

// noteLines lists the actions in flight, for a caller that holds the lock.
func (l *lifecycle) noteLines() []string {
	var lines []string
	for _, key := range slices.Sorted(maps.Keys(l.actions)) {
		lines = append(lines, l.actions[key]())
	}
	return lines
}
