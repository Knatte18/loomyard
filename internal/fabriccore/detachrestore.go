// detachrestore.go holds the rule of what to do with a code worktree that may be detached from its task branch.

package fabriccore

// DetachRestoreAction is what to do with a code worktree's detach marker and checkout.
type DetachRestoreAction int

const (
	// DetachRestoreDropMarker leaves the checkout alone and removes the marker, which is stale.
	DetachRestoreDropMarker DetachRestoreAction = iota
	// DetachRestoreStay changes nothing, for the caller to judge the worktree as it stands.
	DetachRestoreStay
	// DetachRestoreCheckout checks the marker's branch out again, then removes the marker.
	DetachRestoreCheckout
)

// DecideDetachRestore says what to do with a worktree.
// It is given whether the HEAD is detached and whether a detach marker stands.
// It is also given whether the worktree holds uncommitted or untracked paths.
// A worktree that is not detached has only a stale marker to lose.
// A detached worktree with no marker, or with dirty paths, stays as it is.
// A detached, clean worktree with a marker goes back to the marker's branch.
func DecideDetachRestore(detached, marker, dirty bool) DetachRestoreAction {
	if !detached {
		return DetachRestoreDropMarker
	}
	if !marker || dirty {
		return DetachRestoreStay
	}
	return DetachRestoreCheckout
}
