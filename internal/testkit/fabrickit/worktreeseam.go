// worktreeseam.go records the events fabric's worktree seam hears, passing each to the seam it wraps.
// It also holds the assertions on those events.

package fabrickit

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The two kinds of worktree event.
const (
	WorktreeMade   = "made"
	WorktreeTookIn = "took in"
)

// WorktreeSeam is a receiver of the two events fabric reports about a worktree.
type WorktreeSeam interface {
	// Made reports a worktree that was made.
	Made(event fabriclayout.WorktreeEvent) error
	// TookIn reports a worktree whose checked-out branch moved to new commits.
	TookIn(event fabriclayout.WorktreeEvent) error
}

// RecordedWorktreeEvent is one event a recorder heard, with what held true when it fired.
type RecordedWorktreeEvent struct {
	Kind  string
	Event fabriclayout.WorktreeEvent
	// BoltPresent is whether the Bolt checkout existed when the event was heard.
	BoltPresent bool
	// Checks holds the result of each of the recorder's checks, under the check's name.
	Checks map[string]bool
}

// WorktreeSeamRecorder records each event it hears and then passes it to the seam it wraps, whose answer it returns.
// It refuses nothing of its own.
// It is safe for concurrent use once its fields are set.
type WorktreeSeamRecorder struct {
	// Inner takes each event once the event is recorded.
	Inner WorktreeSeam
	// Checks are run as each event is heard, and their results are recorded with it.
	Checks map[string]func(kind string, event fabriclayout.WorktreeEvent) bool

	mu     sync.Mutex
	events []RecordedWorktreeEvent
	onMade func(fabriclayout.WorktreeEvent)
}

// Made records a made event and passes it on.
func (r *WorktreeSeamRecorder) Made(event fabriclayout.WorktreeEvent) error {
	r.record(WorktreeMade, event)
	return r.Inner.Made(event)
}

// TookIn records a took-in event and passes it on.
func (r *WorktreeSeamRecorder) TookIn(event fabriclayout.WorktreeEvent) error {
	r.record(WorktreeTookIn, event)
	return r.Inner.TookIn(event)
}

func (r *WorktreeSeamRecorder) record(kind string, event fabriclayout.WorktreeEvent) {
	_, boltErr := os.Stat(event.BoltDir)
	recorded := RecordedWorktreeEvent{Kind: kind, Event: event, BoltPresent: boltErr == nil, Checks: map[string]bool{}}
	for name, check := range r.Checks {
		recorded.Checks[name] = check(kind, event)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, recorded)
	if kind == WorktreeMade && r.onMade != nil {
		r.onMade(event)
	}
}

// OnMadeDo makes the recorder run fn on every made event, after recording it and before passing it on.
// A nil fn clears it.
func (r *WorktreeSeamRecorder) OnMadeDo(fn func(fabriclayout.WorktreeEvent)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onMade = fn
}

// Under returns the recorded events of kind whose root is dir or lies under it, in the order they fired.
func (r *WorktreeSeamRecorder) Under(dir, kind string) []RecordedWorktreeEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	var found []RecordedWorktreeEvent
	for _, recorded := range r.events {
		root := recorded.Event.Root
		if recorded.Kind == kind && (root == dir || strings.HasPrefix(root, dir+string(filepath.Separator))) {
			found = append(found, recorded)
		}
	}
	return found
}

// Count returns how many events the recorder has heard.
func (r *WorktreeSeamRecorder) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

// RequireOneWorktreeEvent fails the test unless exactly one event of kind lies under dir, and returns it.
func RequireOneWorktreeEvent(t testing.TB, seam *WorktreeSeamRecorder, dir, kind string) RecordedWorktreeEvent {
	t.Helper()
	found := seam.Under(dir, kind)
	if len(found) != 1 {
		t.Fatalf("%q events under %s = %d; want 1", kind, dir, len(found))
	}
	return found[0]
}

// RequireCloneMadeWorktreeEvent fails the test unless a clone under dir fired two made events for one worktree.
// It returns the first of them.
// The first is the clone's wiring event; the second is the one its hub walk fires when it reconciles the prime.
func RequireCloneMadeWorktreeEvent(t testing.TB, seam *WorktreeSeamRecorder, dir string) RecordedWorktreeEvent {
	t.Helper()
	found := seam.Under(dir, WorktreeMade)
	if len(found) != 2 || found[0].Event.Root != found[1].Event.Root {
		t.Fatalf("%q events under %s = %+v; want the clone's event and its hub walk's, both for one worktree", WorktreeMade, dir, found)
	}
	return found[0]
}

// RequireWorktreeSeamWarning fails the test unless warning names worktree and heal, the way forward that repairs it.
func RequireWorktreeSeamWarning(t testing.TB, label, warning, worktree, heal string) {
	t.Helper()
	if !strings.Contains(warning, worktree) || !strings.Contains(warning, heal) {
		t.Errorf("%s = %q; want it to name %s and %q", label, warning, worktree, heal)
	}
}
