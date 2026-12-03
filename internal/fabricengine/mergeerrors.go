// mergeerrors.go declares the typed errors of the merge verbs.
// Every error message is a fixed string: detail such as the offending branch sits in a typed error's fields.

package fabricengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
)

// MergeGuardError aggregates every failed merge precondition as a sorted, deduplicated list of fixed reason strings,
// so the error discloses no failure order.
// Checkout and DirtyPaths carry the detail of the dirty-worktree reason, outside Error():
// Checkout is the absolute path of the code checkout the guard read.
// DirtyPaths lists its tracked dirty paths relative to it, slash-separated and sorted.
// Both are set only beside that reason, and DirtyPaths is then never empty.
type MergeGuardError struct {
	Reasons    []string
	Checkout   string
	DirtyPaths []string
}

// Error implements the error interface, joining the aggregated reasons with "; ".
func (e *MergeGuardError) Error() string {
	return "fabricengine: merge preconditions failed: " + strings.Join(e.Reasons, "; ")
}

// has reports whether e's aggregated reasons include reason.
func (e *MergeGuardError) has(reason string) bool {
	for _, r := range e.Reasons {
		if r == reason {
			return true
		}
	}
	return false
}

// WorktreeDirty reports whether e's aggregated reasons include the dirty-worktree guard reason.
func (e *MergeGuardError) WorktreeDirty() bool {
	return e.has(fabriccore.MergeReasonWorktreeDirty)
}

// AlreadyInProgress reports whether e's aggregated reasons include the merge-already-in-progress guard reason.
func (e *MergeGuardError) AlreadyInProgress() bool {
	return e.has(fabriccore.MergeReasonAlreadyInProgress)
}

// NotSynced reports whether e's aggregated reasons include the branch-not-synced-to-upstream guard reason.
func (e *MergeGuardError) NotSynced() bool {
	return e.has(fabriccore.MergeReasonNotSynced)
}

// DetachedHead reports whether e's aggregated reasons include the checkout-is-not-on-a-branch guard reason.
func (e *MergeGuardError) DetachedHead() bool {
	return e.has(fabriccore.MergeReasonDetachedHead)
}

// withDirt sets Checkout and DirtyPaths on e when paths is not empty, and returns e.
func (e *MergeGuardError) withDirt(checkout string, paths []string) *MergeGuardError {
	if len(paths) > 0 {
		e.Checkout = checkout
		e.DirtyPaths = paths
	}
	return e
}

// newMergeGuardError builds a *MergeGuardError from reasons, sorting and deduplicating them first
// so the reported list never reveals evaluation order or arity.
func newMergeGuardError(reasons []string) *MergeGuardError {
	return &MergeGuardError{Reasons: fabriccore.MergeGuardReasons(reasons)}
}

// ErrMergeInRequired reports a merge that produced conflicts and was aborted on both sides.
// The caller runs `lym fabric merge-in` in the source branch's own worktree first, then retries.
// Source names the offending branch.
// A remedy in an error message names the CLI command, since an operator reads the message verbatim.
type ErrMergeInRequired struct{ Source string }

// Error implements the error interface with a fixed message that does not include Source.
func (e *ErrMergeInRequired) Error() string {
	return `fabricengine: merge produced conflicts and was aborted; run "lym fabric merge-in" in the source branch's own worktree first, then retry`
}

// ErrForeignMergeState reports git merge state on either side that fabric did not start.
// Every mutating merge verb returns it, and the foreign state is left untouched.
type ErrForeignMergeState struct{}

// Error implements the error interface with a fixed message.
func (e *ErrForeignMergeState) Error() string {
	return "fabricengine: git merge state exists that fabric did not start; conclude or abort it with plain git, then retry"
}

// ErrNoMergeInProgress reports that neither a fabric merge record nor foreign git merge state exists on either side.
// The verbs that continue or abort a merge return it.
type ErrNoMergeInProgress struct{}

// Error implements the error interface with a fixed message.
func (e *ErrNoMergeInProgress) Error() string {
	return "fabricengine: no merge in progress"
}

// ErrMergeIncomplete reports that the conclude phase did not land the commits of both sides.
// Running `lym fabric merge --continue` again finishes the merge.
type ErrMergeIncomplete struct{}

// Error implements the error interface with a fixed message.
func (e *ErrMergeIncomplete) Error() string {
	return `fabricengine: merge conclude did not finish; run "lym fabric merge --continue" again`
}

// ErrMergeInProgress reports that a fabric merge record exists on the pair.
// Every other mutating verb returns it while the record exists.
type ErrMergeInProgress struct{}

// Error implements the error interface with a fixed message.
func (e *ErrMergeInProgress) Error() string {
	return `fabricengine: a merge is in progress; run "lym fabric merge --continue" or "lym fabric merge --abort" first`
}
