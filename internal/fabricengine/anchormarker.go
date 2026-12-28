// anchormarker.go writes, commits and reads from git the `.lym-anchor` markers at the root of a weft branch.
// It is the one marker writer outside the anchor move.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// refuseEmptyOwnMarker returns an error naming the file and the way forward
// when the marker file at the weft worktree root at weftPath is present and blank, and nil otherwise.
// It touches nothing.
func refuseEmptyOwnMarker(weft *gitrepo.Repo, weftPath string) error {
	markerPath := filepath.Join(weftPath, lymcwd.AnchorFileName)
	data, err := os.ReadFile(markerPath)
	if err != nil || !fabriccore.BlankMarker(string(data)) {
		return nil
	}

	committed, found, readErr := weft.FileAt("HEAD", lymcwd.AnchorFileName)
	holdsAnchor := readErr == nil && found && !fabriccore.BlankMarker(string(committed))
	return errors.New(fabriccore.EmptyMarkerMessage(lymcwd.AnchorFileName, markerPath, weftPath, holdsAnchor))
}

// commitAnchorMarker writes anchor into the marker file at the root of the weft worktree and commits that one path.
// It holds the weft write lock for both, pushes nothing, and returns the commit's SHA, empty when nothing changed.
// A marker path replaced by a link cannot redirect the write out of the worktree.
// It writes nothing while files of an unfinished branch move are uncommitted.
func commitAnchorMarker(rec *Mutations, weft *gitrepo.Repo, weftPath, anchor, subject string) (string, error) {
	lockDir, err := ensureWeftLockDirAt(weft, weftPath)
	if err != nil {
		return "", err
	}
	writeLock, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return "", fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	defer func() { _ = writeLock.Release() }()

	if err := refuseHalfMoved(weft, weftPath, nil); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(weftPath)
	if err != nil {
		return "", fmt.Errorf("fabricengine: open weft root %s: %w", weftPath, err)
	}
	defer func() { _ = root.Close() }()

	if err := root.WriteFile(lymcwd.AnchorFileName, []byte(anchor+"\n"), 0o644); err != nil {
		return "", fmt.Errorf("fabricengine: write %s in %s: %w", lymcwd.AnchorFileName, weftPath, err)
	}
	rec.Append(fabriclayout.KindFileWritten, filepath.Join(weftPath, lymcwd.AnchorFileName), "")

	sha, committed, err := weft.StageAndCommit(subject, []string{lymcwd.AnchorFileName})
	if err != nil {
		return "", fmt.Errorf("fabricengine: commit %s in %s: %w", lymcwd.AnchorFileName, weftPath, err)
	}
	if committed {
		rec.Append(fabriclayout.KindCommitCreated, weftPath, sha)
	}
	return sha, nil
}

// committedMarker reads the marker file at the root of rev's tree through git objects only.
// An absent file reports found false; a blank one reports found true with an empty marker.
func committedMarker(repo *gitrepo.Repo, repoDir, rev string) (marker string, found bool, err error) {
	data, err := showFile(repo, rev, lymcwd.AnchorFileName)
	if err != nil {
		return "", false, fmt.Errorf("read the committed %s at %s in %s: %w", lymcwd.AnchorFileName, rev, repoDir, err)
	}
	if data == nil {
		return "", false, nil
	}
	return strings.TrimSpace(string(data)), true, nil
}

// treeAnchor answers the anchor of the branch at rev: its committed marker, else a tree-derived anchor, else fallback.
func treeAnchor(repo *gitrepo.Repo, repoDir, rev string, names []string, fallback string) (string, error) {
	marker, found, err := committedMarker(repo, repoDir, rev)
	if err != nil {
		return "", err
	}
	facts := fabriccore.TreeAnchorFacts{MarkerFound: found, Marker: marker, Names: names, Fallback: fallback}
	if found && !fabriccore.BlankMarker(marker) {
		facts.MarkerAnchor, facts.MarkerErr = lymcwd.ValidateAnchorRel(marker)
	} else {
		dirs, err := repo.TreeDirs(rev)
		if err != nil {
			return "", fmt.Errorf("list the directories of %s in %s: %w", rev, repoDir, err)
		}
		facts.Dirs = dirs
	}

	anchor, err := fabriccore.TreeAnchor(facts)
	if err != nil {
		return "", fmt.Errorf("the committed %s at %s in %s is unusable: %w", lymcwd.AnchorFileName, rev, repoDir, err)
	}
	return filepath.FromSlash(anchor), nil
}

// recordAdoptedWeftAnchor gives the adopted weft branch checked out at weftPath the marker it lacks.
// A branch whose committed marker is absent or blank gets an anchor derived from its tip tree.
// The derivation takes names as the wired names.
// It returns the Location of the pair slug at its own anchor.
func recordAdoptedWeftAnchor(rec *Mutations, weft *gitrepo.Repo, hubPath, slug, weftPath string, names []string) (*lymcwd.Location, error) {
	marker, _, err := committedMarker(weft, weftPath, "HEAD")
	if err != nil {
		return nil, err
	}
	if marker == "" {
		current, err := lymcwd.NamedWorktree(hubPath, slug)
		if err != nil {
			return nil, err
		}
		anchor, err := treeAnchor(weft, weftPath, "HEAD", names, current.AnchorRel)
		if err != nil {
			return nil, err
		}
		if _, err := commitAnchorMarker(rec, weft, weftPath, anchor, "fabric add: record anchor "+anchor); err != nil {
			return nil, err
		}
	}
	return lymcwd.NamedWorktree(hubPath, slug)
}
