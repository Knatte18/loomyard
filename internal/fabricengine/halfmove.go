// halfmove.go marks a replay's move of a branch with a local tag for as long as git may leave the move half made.
// It also refuses to go on over files that such a move left in the checkout.

package fabricengine

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
)

// halfMoveTagPrefix is the prefix of the local tag that marks a move of a branch while git makes it.
// The tag is named for the branch and the commit the move starts from, and it holds the commit the move goes to.
const halfMoveTagPrefix = setAsideTagPrefix + "half-move/"

// errReplayMoveFailed marks a failed move of a branch that may have left files of the move in the checkout.
var errReplayMoveFailed = errors.New("git failed to move the branch and may have left files of the move in the checkout")

// halfMoveTagsOf returns the prefix of the tags that mark a move of the branch checked out in repo.
func halfMoveTagsOf(repo *gitrepo.Repo) (string, error) {
	branch, _, err := repo.HeadRef()
	if err != nil {
		return "", err
	}
	// No branch is named HEAD, so a detached checkout shares its marks with no branch.
	return halfMoveTagPrefix + cmp.Or(branch, "HEAD") + "/", nil
}

// moveUnderMark moves the branch checked out in repo to the commit to with move, which git may leave half made.
// A tag marks the move from before it starts until no file of it can be left in the checkout.
// After an error, the tag stands only when files of the move may be left in the checkout.
func moveUnderMark(repo *gitrepo.Repo, to string, move func(sha string) error) error {
	from, err := repo.CurrentSHA()
	if err != nil {
		return err
	}
	if from == to {
		return move(to)
	}
	prefix, err := halfMoveTagsOf(repo)
	if err != nil {
		return err
	}
	tag := prefix + from[:fabriclayout.ArchiveTagSHALen]
	if err := repo.CreateTag(tag, to); err != nil {
		return fmt.Errorf("mark the move from %s to %s: %w", from, to, err)
	}

	moveErr := move(to)
	if moveErr != nil && !gitrepo.IsLocalChangeRefusal(moveErr) {
		if files, err := halfMovedFiles(repo, from, to); err != nil || len(files) > 0 {
			return fmt.Errorf("%w: %w", errReplayMoveFailed, errors.Join(moveErr, err))
		}
	}
	if err := dropLocalTag(repo, tag, to); err != nil {
		logger.Warn("fabricengine: the tag of an ended branch move could not be dropped", "tag", tag, "error", err)
	}
	return moveErr
}

// halfMovedFiles returns, sorted, the uncommitted files of repo's checkout that a move between from and to rewrites.
func halfMovedFiles(repo *gitrepo.Repo, from, to string) ([]string, error) {
	rewritten, err := diffNames(repo, from, to, nil)
	if err != nil {
		return nil, err
	}
	changed, err := repo.WorktreeChangedFiles()
	if err != nil {
		return nil, err
	}
	files := slices.DeleteFunc(changed, func(file string) bool { return !slices.Contains(rewritten, file) })
	slices.Sort(files)
	return files, nil
}

// refuseHalfMoved refuses the checkout at path while it holds uncommitted files of a move that never ended.
// Git writes the files of a move before it moves the branch, and a file it cut short would lose lines in a commit.
// own are the files the caller wrote itself, relative to path, and they alone never refuse.
// It drops the tag of a move that left no file.
// repo is the handle on path, and the caller holds the lock its commits are made under.
func refuseHalfMoved(repo *gitrepo.Repo, path string, own []string) error {
	head, err := repo.CurrentSHA()
	if errors.Is(err, gitrepo.ErrNoCommits) {
		return nil
	}
	if err != nil {
		return err
	}
	prefix, err := halfMoveTagsOf(repo)
	if err != nil {
		return err
	}
	tag := prefix + head[:fabriclayout.ArchiveTagSHALen]
	to, err := repo.RefSHA("refs/tags/" + tag)
	if errors.Is(err, gitrepo.ErrRefNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	files, err := halfMovedFiles(repo, head, to)
	if err != nil {
		return fmt.Errorf("read the files a branch move left in %s: %w", path, err)
	}
	if len(files) == 0 {
		return dropLocalTag(repo, tag, to)
	}
	files = slices.DeleteFunc(files, func(file string) bool { return slices.Contains(own, file) })
	if len(files) == 0 {
		return nil
	}
	return fmt.Errorf("a replay in %s ended inside a move of the branch, marked by the tag %s, and may have left these files half written: %s; "+
		"way forward: check each, put back those that hold a half-made move with `git -C %s restore --staged --worktree -- <file>`, "+
		"delete such a file only when git lists it as untracked, commit those that are a write of their own with git, "+
		"delete the tag with `git -C %s tag -d %s`, then run the verb again",
		path, tag, strings.Join(files, " "), path, path, tag)
}

// settleHalfMoves refuses the checkout at path while it holds uncommitted files of a move that never ended.
// It then drops the tags of the branch's earlier moves, which ended on another commit.
// repo is the handle on path, and the caller holds the locks of a replay there.
func settleHalfMoves(repo *gitrepo.Repo, path string) error {
	if err := refuseHalfMoved(repo, path, nil); err != nil {
		return err
	}
	marks, err := halfMoveMarks(repo)
	if err != nil {
		return err
	}
	for _, mark := range marks {
		if err := dropLocalTag(repo, strings.TrimPrefix(mark.Name, "refs/tags/"), mark.Object); err != nil {
			return err
		}
	}
	return nil
}

// halfMoveMarks lists the tags that mark a move of the branch checked out in repo.
func halfMoveMarks(repo *gitrepo.Repo) ([]gitrepo.RefEntry, error) {
	prefix, err := halfMoveTagsOf(repo)
	if err != nil {
		return nil, err
	}
	refs, err := repo.ForEachRef("refs/tags/" + prefix)
	if err != nil {
		return nil, fmt.Errorf("list the tags of unfinished branch moves: %w", err)
	}
	// A deeper name marks a move of another branch, whose name starts with this one's.
	return slices.DeleteFunc(refs, func(ref gitrepo.RefEntry) bool {
		return strings.Contains(strings.TrimPrefix(ref.Name, "refs/tags/"+prefix), "/")
	}), nil
}
