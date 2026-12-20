// choices.go holds the pure decisions of the own-hold walk, the launch's remote-control strand and the hub notifiers.
// Each takes the facts its caller read and reads nothing itself.

package orchcli

import "strings"

// holdStepFacts is what the walk for a hold of this machine knows about one subject.
type holdStepFacts struct {
	// root reports whether the subject is the root.
	root bool
	// listed reports whether a hold of this machine lists the subject.
	listed bool
	// ownOwner reports whether the subject's board entry records an owner of its own.
	ownOwner bool
}

// holdStep is what the walk for a hold of this machine does at one subject.
type holdStep int

const (
	// holdCovered ends the walk: a hold of this machine covers the subject.
	holdCovered holdStep = iota
	// holdNotCovered ends the walk: no hold of this machine covers the subject.
	holdNotCovered
	// holdUp moves the walk to the subject above.
	holdUp
)

// ownHoldStep returns the walk's step at the subject f describes.
func ownHoldStep(f holdStepFacts) holdStep {
	switch {
	case f.listed:
		return holdCovered
	case f.root || f.ownOwner:
		return holdNotCovered
	default:
		return holdUp
	}
}

// remoteStrandFacts is what a launch knows when it picks the strand whose remote session name it passes.
type remoteStrandFacts struct {
	// enabled reports whether remote control is switched on and the orch's engine has it.
	enabled bool
	// listed reports whether the orch strand is listed, and listedName is its name.
	listed     bool
	listedName string
	// fixedName is the worktree's fixed orch strand name, and fixedErr why it could not be read.
	fixedName string
	fixedErr  error
}

// remoteControlStrand returns the strand whose remote session name a launch forms.
// It reports false for a launch without remote control: one not enabled, or an unlisted strand with no fixed name.
func remoteControlStrand(f remoteStrandFacts) (string, bool) {
	switch {
	case !f.enabled:
		return "", false
	case f.listed:
		return f.listedName, true
	case f.fixedErr != nil:
		return "", false
	default:
		return f.fixedName, true
	}
}

// noticeHubFacts holds a notifier's own hub path and the path a notice names, both cleaned.
type noticeHubFacts struct {
	own, named string
}

// noticeForHub reports whether a notice belongs to the notifier's hub.
func noticeForHub(f noticeHubFacts) bool {
	return f.named == f.own
}

// hubEntryFacts is one entry of a hub directory.
type hubEntryFacts struct {
	name  string
	isDir bool
}

// drivableEntry reports whether a hub entry may be a worktree a lym verb can run from:
// a directory whose name opens with neither a dot nor an underscore.
func drivableEntry(f hubEntryFacts) bool {
	return f.isDir && !strings.HasPrefix(f.name, ".") && !strings.HasPrefix(f.name, "_")
}
