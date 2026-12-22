// rescue.go holds the rules of a rescue push.
// They decide what defers or moves it, its branch name and ref, and which branch a worktree rescues.

package fabriccore

import (
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// RescueFacts is what is read so far of one rescue push.
type RescueFacts struct {
	// LockTaken reports that the pair's teardown lock is held.
	LockTaken bool
	// Name is the rescue branch asked for, empty to open a new one.
	Name string
	// Branch is the branch rescued, empty while unread.
	Branch string
	// Now dates a new rescue branch's name.
	Now time.Time
	// PushRejected reports that origin rejected the push, and TransportFailure that it could not be reached.
	PushRejected     bool
	TransportFailure bool
	// NamespacedRef is the origin ref of the rescue branch in the store's namespace.
	// PlainRef is its ref outside any namespace.
	// Both are empty while unread.
	NamespacedRef string
	PlainRef      string
}

// RescueAnswer is what the facts read so far decide of a rescue push.
type RescueAnswer struct {
	// Defer reports that the push waits on something passing.
	Defer bool
	// Moved reports that the local tip no longer descends from the rescue branch's tip.
	Moved bool
	// Name is the rescue branch to push.
	Name string
	// Ref is the ref the rescue records, empty when it is the plain branch ref.
	Ref string
}

// RescueChoice decides a rescue push from what is read of it.
// It defers without the lock and on an unreached origin, and reads a rejected push as a moved branch.
// An empty name opens a new branch once the rescued branch is read.
func RescueChoice(f RescueFacts) RescueAnswer {
	answer := RescueAnswer{
		Defer: !f.LockTaken || (!f.PushRejected && f.TransportFailure),
		Moved: f.PushRejected,
		Name:  f.Name,
	}
	if f.Name == "" && f.Branch != "" {
		answer.Name = fabriclayout.RescueBranchName(f.Branch, f.Now)
	}
	if f.NamespacedRef != f.PlainRef {
		answer.Ref = f.NamespacedRef
	}
	return answer
}

// RescuedBranch returns the name of the branch a worktree rescues.
// On the code side a detach marker that was read and stands wins over the checked-out branch.
// marked reports that the marker was read, stands that it stands, and marker is the branch it names.
func RescuedBranch(codeSide, marked, stands bool, marker, checkedOut string) string {
	if codeSide && marked && stands {
		return marker
	}
	return checkedOut
}
