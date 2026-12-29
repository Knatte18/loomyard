// teardownrefusal.go words the refusals of a pair's teardown for the run whose resume settles them.

package battencli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/pairteardown"
)

// teardownRefusal rewords the teardown refusals that a resume of the run settles, naming that resume.
// It passes every other error through unchanged.
// The refusals cover work the teardown would lose in the pair's sibling or in a submodule of a review pair.
// They also cover a push of the pair still running and a failed archive of the run records.
// The last one they cover is a directory left at the task worktree's path.
// The dirty sibling's own refusal leaves --force as the way out, so its text must not be repeated:
// --force would discard the records this task exists to keep.
// An archive failure is most often an unreachable remote, but not always,
// so its text points at the wrapped cause rather than naming one.
func teardownRefusal(err error, slug string) error {
	if errors.Is(err, fabricengine.ErrStrayPathKept) {
		return fmt.Errorf("the pair for %q was removed, but a directory stays at its task worktree path: %w; once it is deleted, resume this run with \"lym batten run %s\"", slug, err, slug)
	}
	if errors.Is(err, fabricengine.ErrArchiveFailed) {
		return fmt.Errorf("the pair for %q was left in place because archiving its run records to the remote failed: %w; fix the failure named here (most often an unreachable remote), then resume this run with \"lym batten run %s\"", slug, err, slug)
	}
	if errors.Is(err, pairteardown.ErrSubmoduleWork) {
		return fmt.Errorf("%w; once that work is saved, resume this run with \"lym batten run %s\"", err, slug)
	}
	if errors.Is(err, fabricengine.ErrPairPushRunning) {
		return fmt.Errorf("the pair for %q was left in place because a push of it is still running; once it finishes, resume this run with \"lym batten run %s\": %w", slug, slug, err)
	}
	if !errors.Is(err, fabricengine.ErrPairSiblingDirty) {
		return err
	}
	return siblingDirtyRefusal{
		msg: fmt.Sprintf("the pair for %q was left in place because its sibling worktree under the hub holds work the teardown would lose: content outside the run record paths, commits only its detached HEAD holds, or work in a submodule of it; inspect that sibling worktree, commit or remove that content by hand, give such commits a branch and push submodule work, then resume this run with \"lym batten run %s\"", slug, slug),
		err: err,
	}
}

// siblingDirtyRefusal carries batten's own remedy text for a dirty pair sibling.
// It unwraps to fabric's refusal without repeating that refusal's text, which names --force.
type siblingDirtyRefusal struct {
	msg string
	err error
}

// Error implements error.
func (r siblingDirtyRefusal) Error() string { return r.msg }

// Unwrap returns fabric's refusal.
func (r siblingDirtyRefusal) Unwrap() error { return r.err }
