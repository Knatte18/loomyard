// resetremote.go holds the rule of what a code reset does to the remote task branch of a pair.

package fabriccore

import "fmt"

// RemoteResetAction is what a code reset does to the remote task branch.
type RemoteResetAction int

const (
	// RemoteResetSkip leaves the remote task branch alone.
	RemoteResetSkip RemoteResetAction = iota
	// RemoteResetRefuse refuses the reset because the remote task branch holds commits the checkout lacks.
	RemoteResetRefuse
	// RemoteResetUpdate moves the remote task branch to the reset target under a lease on the remote tip.
	RemoteResetUpdate
)

// RemoteResetFacts are what a code reset reads about the remote task branch.
type RemoteResetFacts struct {
	// OriginTip is the tip of the remote task branch, empty when the remote has none.
	OriginTip string
	// OriginOnly lists the commits of the remote task branch that the checkout lacks.
	OriginOnly []string
	// PastTip lists the commits of the reset target that the remote tip lacks.
	// It is read only when the remote has a tip and holds no commit the checkout lacks.
	PastTip []string
}

// DecideRemoteReset decides what a code reset does to the remote task branch.
// A skipped push, a remote with no tip, and a target that holds nothing past the remote tip all leave the branch alone.
// A remote holding commits the checkout lacks refuses, since moving the branch would discard them.
// Any other state moves the branch under a lease on the remote tip.
// read is called at most once, and not at all when the push is skipped,
// so the caller reads from the remote only when the answer needs it.
// An error from read is returned unchanged.
func DecideRemoteReset(skipPush bool, read func() (RemoteResetFacts, error)) (RemoteResetAction, error) {
	if skipPush {
		return RemoteResetSkip, nil
	}
	facts, err := read()
	if err != nil {
		return RemoteResetSkip, err
	}
	switch {
	case facts.OriginTip == "":
		return RemoteResetSkip, nil
	case len(facts.OriginOnly) > 0:
		return RemoteResetRefuse, nil
	case len(facts.PastTip) == 0:
		return RemoteResetSkip, nil
	}
	return RemoteResetUpdate, nil
}

// RemoteDivergenceWayForward returns the way forward for a remote task branch holding commits the checkout lacks.
// It offers the `ours` merge for the run's own abandoned commits, because it takes no content and cannot conflict.
// It never offers a plain merge.
func RemoteDivergenceWayForward(remote, branch string) string {
	return fmt.Sprintf("way forward: if those commits are this run's own abandoned work, run `git merge --strategy ours %s/%s` in the task worktree, "+
		"which takes no content and cannot conflict, then re-run this reset, which rewinds both the checkout and the remote task branch and discards what the merge brought in; "+
		"if they may be someone else's work, do not re-run this reset, which would discard them, and leave the rewind to the operator", remote, branch)
}
