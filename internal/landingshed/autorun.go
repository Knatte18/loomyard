// autorun.go stops the landing of an unapproved change to an autorun file:
// one that an editor, direnv, Claude Code or Codex runs on its own in the file's directory.
// It also holds the operator's approval record, and its reads and writes.

package landingshed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/autorunfiles"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// AutorunApproval is the operator's approval of a task's autorun files for landing.
// It names the task head the operator approved at and the autorun files listed there,
// so it covers those files alone, as they stood at that head.
type AutorunApproval struct {
	// TaskHead is the task head the operator approved at.
	TaskHead string `json:"task_head"`
	// Paths are the autorun files the change held at that head, as the operator saw them listed.
	Paths []string `json:"paths,omitempty"`
}

// ReadAutorunApproval reads the approval record at path under the lock at lockPath.
// It reports whether a record was found; an absent record is no approval and no error.
func ReadAutorunApproval(path, lockPath string) (AutorunApproval, bool, error) {
	return state.ReadJSON[AutorunApproval](path, lockPath)
}

// WriteAutorunApproval writes approval to the record at path under the lock at lockPath, replacing any record there.
func WriteAutorunApproval(path, lockPath string, approval AutorunApproval) error {
	return state.WriteJSON(path, lockPath, approval)
}

// AutorunFilesChanged returns the autorun files that the change from base to head adds or changes.
// changed reads the paths that differ between two commits.
// worktreeRoot is the worktree checked out at head: a path absent there was deleted, and a deletion runs nothing.
func AutorunFilesChanged(worktreeRoot, base, head string, changed func(from, to string) ([]string, error)) ([]string, error) {
	paths, err := changed(base, head)
	if err != nil {
		return nil, fmt.Errorf("read the paths that differ from %s to %s: %w", base, head, err)
	}
	return autorunfiles.Present(worktreeRoot, paths)
}

// autorunStop halts a landing whose change adds or changes an autorun file the operator has not approved as it stands.
// The change runs from the task's branch point with its parent to the task head.
// An approval holds when it lists every autorun file of the change and none differs from its head to the task head.
// A link or a nested repository runs content that no path comparison sees,
// so the approval of a change holding one holds at the approved head alone.
// A parent that already holds the task's work lands nothing new, so it is not checked.
// The halt names each file and the operator's approval from a host shell as the way forward.
// It returns nil when the landing may go on, and checks nothing while a seam it reads is unwired.
func (fz *Finalize) autorunStop(ctx context.Context) *ending {
	deps := fz.deps
	if deps.AutorunApproval == nil || deps.ChangedPaths == nil || deps.MergeBase == nil || deps.TaskHead == nil {
		return nil
	}
	failed := func(what string, err error) *ending {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: %s for the autorun check: %w", finalizeName, what, err))
	}
	head, err := deps.TaskHead()
	if err != nil {
		return failed("read the task head", err)
	}
	base, err := BranchPoint(deps.MergeRecordPath, func() (string, error) { return deps.MergeBase("refs/heads/" + deps.ParentBranch) })
	if err != nil {
		return failed("read the task's branch point", err)
	}
	touched, err := AutorunFilesChanged(deps.WorktreeRoot, base, head, deps.ChangedPaths)
	if err != nil {
		return failed("read the change's autorun files", err)
	}
	if len(touched) == 0 {
		return nil
	}
	held, err := fz.parentHoldsWork()
	if err != nil {
		return halt(ctx, finalizeName, ownerHoldsReadReason(err))
	}
	if held {
		return nil
	}
	approval, found, err := deps.AutorunApproval()
	if err != nil {
		return failed("read the operator's approval", err)
	}
	var uncompared string
	if found && approval.TaskHead != "" {
		since, err := deps.ChangedPaths(approval.TaskHead, head)
		switch {
		case err != nil:
			logger.Warn("landingshed: could not compare the autorun files with the approved head, so the approval does not hold", "producer", finalizeName, "approved_head", approval.TaskHead, "cause", err)
			uncompared = fmt.Sprintf("; the approval at head %s could not be compared with the task head: %v, so it must be given again with `lym loom autorun-approve`", approval.TaskHead, err)
		case len(autorunfiles.Touched(since)) == 0 && !sharesPath(since, touched) && listsEvery(approval.Paths, touched) && (approval.TaskHead == head || allRegularFiles(deps.WorktreeRoot, touched)):
			logger.Info("landingshed: the operator approved the change's autorun files as they stand", "producer", finalizeName, "files", touched, "approved_head", approval.TaskHead)
			return nil
		}
	}
	quoted := make([]string, len(touched))
	for i, path := range touched {
		quoted[i] = strconv.Quote(path)
	}
	return halt(ctx, finalizeName, fmt.Sprintf("the change adds or changes %s, which an editor, direnv, Claude Code or Codex runs or obeys on its own when it opens or enters the directory or starts a session there, outside every confinement, and the operator has not approved them as they stand%s; a skill, agent or command file is listed when it or its skill declares hooks, MCP servers, a Codex notify command or a tool or permission grant beyond reading, holds an inline command, belongs to a plugin skill, is a link or a nested repository, or has a header or TOML that does not parse, and correcting text that does not parse clears the halt; way forward: the operator reviews each in the task worktree %s and, to land them, runs `lym loom autorun-approve` there from a host shell, or removes the change to them from the task branch; then `lym loom resume`", strings.Join(quoted, ", "), uncompared, deps.WorktreeRoot))
}

// listsEvery reports whether listed names every path of paths, without regard to case.
func listsEvery(listed, paths []string) bool {
	return !slices.ContainsFunc(paths, func(path string) bool {
		return !slices.ContainsFunc(listed, func(name string) bool { return strings.EqualFold(name, path) })
	})
}

// sharesPath reports whether a and b hold a path in common.
func sharesPath(a, b []string) bool {
	return slices.ContainsFunc(a, func(path string) bool { return slices.Contains(b, path) })
}

// allRegularFiles reports whether each of paths is a regular file in the worktree at root; an unreadable path is not.
func allRegularFiles(root string, paths []string) bool {
	return !slices.ContainsFunc(paths, func(path string) bool {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(path)))
		return err != nil || !info.Mode().IsRegular()
	})
}
