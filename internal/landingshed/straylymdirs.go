// straylymdirs.go keeps Finalize from landing a change that adds a path under a lym directory at a worktree root.
// The check stands only where that root is not the anchor.

package landingshed

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// changeStop halts a landing whose change holds a path no landing takes unasked:
// one under a lym directory outside the anchor, or an autorun file the operator has not approved.
// It returns nil when the landing may go on.
func (fz *Finalize) changeStop(ctx context.Context) *ending {
	if end := fz.strayLymStop(ctx); end != nil {
		return end
	}
	return fz.autorunStop(ctx)
}

// strayLymStop halts a landing whose change adds a path under the _lym or .lym directory at the worktree root.
// It does so only when that root is not the anchor.
// lym keeps both directories under the anchor alone, so such a path is a write that missed the anchor.
// The change runs from the task's branch point with its parent to the task head.
// It adds a path the task head's tree holds and the branch point's tree does not, whatever the task worktree holds.
// The directory names are matched case-sensitively,
// so a case variant of one lands even on a filesystem that ignores case.
// A parent that already holds the task's work lands nothing new, so it is not checked.
// The halt names each path and, as the way forward, its removal from the task branch and then `lym loom resume`.
// A read that fails is an error, so the driver steps the landing again.
// It returns nil when the landing may go on.
// It checks nothing while a seam it reads is unwired or the anchor is the worktree root.
func (fz *Finalize) strayLymStop(ctx context.Context) *ending {
	deps := fz.deps
	if deps.ChangedPaths == nil || deps.PathsAt == nil || deps.MergeBase == nil || deps.TaskHead == nil || deps.AnchorPath == "" ||
		filepath.Clean(deps.AnchorPath) == filepath.Clean(deps.WorktreeRoot) {
		return nil
	}
	failed := func(what string, err error) *ending {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s for the lym directory check: %w", finalizeName, what, err))
	}
	head, err := deps.TaskHead()
	if err != nil {
		return failed("read the task head", err)
	}
	base, err := BranchPoint(deps.MergeRecordPath, func() (string, error) { return deps.MergeBase("refs/heads/" + deps.ParentBranch) })
	if err != nil {
		return failed("read the task's branch point", err)
	}
	paths, err := deps.ChangedPaths(base, head)
	if err != nil {
		return failed(fmt.Sprintf("read the paths that differ from %s to %s", base, head), err)
	}
	var candidates []string
	for _, path := range paths {
		top, _, _ := strings.Cut(path, "/")
		if top == lymdirs.LymDirName || top == lymdirs.DotLymDirName {
			candidates = append(candidates, path)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	atHead, err := deps.PathsAt(head, candidates)
	if err != nil {
		return failed(fmt.Sprintf("read which paths %s holds", head), err)
	}
	atBase, err := deps.PathsAt(base, atHead)
	if err != nil {
		return failed(fmt.Sprintf("read which paths %s holds", base), err)
	}
	var stray []string
	for _, path := range atHead {
		if !slices.Contains(atBase, path) {
			stray = append(stray, strconv.Quote(path))
		}
	}
	if len(stray) == 0 {
		return nil
	}
	held, err := fz.parentHoldsWork()
	if err != nil {
		return halt(ctx, finalizeName, ownerHoldsReadReason(err))
	}
	if held {
		return nil
	}
	return halt(ctx, finalizeName, fmt.Sprintf("the change adds %s at the worktree root %s, which is not the anchor %s, and lym keeps its %s and %s directories under the anchor alone; way forward: in the task worktree, remove them from the task branch with git rm and commit, moving any the run needs to the same path under the anchor, then `lym loom resume`", strings.Join(stray, ", "), deps.WorktreeRoot, deps.AnchorPath, lymdirs.LymDirName, lymdirs.DotLymDirName))
}
