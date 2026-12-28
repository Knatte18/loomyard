// shortnamecommit.go declares CommitShortname, the verb that records a repo shortname on a live hub's board.
// Never commit the whole board for it: that would sweep any pending board change in.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
)

// CommitShortname writes shortname to the hub's .lym-shortname record and commits that file alone onto weft:main.
// It holds the board write lock for both steps and never pushes.
// rec accumulates the file write and, when a commit was made, the commit.
// It writes nothing while files of an unfinished branch move may be uncommitted.
func CommitShortname(hub, shortname, message string, rec *Mutations) (sha string, committed bool, err error) {
	lockPath, err := BoardWriteLockPath(hub)
	if err != nil {
		return "", false, err
	}
	l, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: acquire board write lock: %w", err)
	}
	defer func() { _ = l.Release() }()

	boardDir := fabriclayout.BoltDir(hub)
	repo := newSnapshotReader(hub, nil).repo(boardDir)
	if err := refuseHalfMovedBoard(repo, boardDir, nil); err != nil {
		return "", false, err
	}
	if err := WriteShortname(boardDir, shortname); err != nil {
		return "", false, err
	}
	rec.Append(fabriclayout.KindFileWritten, filepath.Join(boardDir, fabriclayout.ShortnameFileName), "")

	sha, committed, err = repo.StageAndCommit(message, fabriclayout.ScopedPathspec("", []string{fabriclayout.ShortnameFileName}))
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: commit %s: %w", fabriclayout.ShortnameFileName, err)
	}
	if committed {
		rec.Append(fabriclayout.KindCommitCreated, boardDir, sha)
	}
	return sha, committed, nil
}
