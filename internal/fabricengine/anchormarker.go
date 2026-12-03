// anchormarker.go writes, commits and reads from git the `.lym-anchor` markers.
// A worktree's own marker sits at the root of its weft branch.
// It is the one marker writer outside the anchor move, and the verbs that record a marker all write through it.
// It also refuses a marker left empty and derives the anchor of a branch that records none.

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

// refuseEmptyOwnMarker returns nil unless the marker file at the weft worktree root at weftPath is blank.
// It returns an error when the file is present and blank, naming the file and the way forward.
// The way forward is restoring the file from git when the committed marker holds the anchor.
// Otherwise it is writing the anchor (or "." for the repo root) into the file and committing it there;
// the verb is then re-run.
// It touches nothing.
// weft is the handle on weftPath.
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

// commitAnchorMarker writes anchor plus a newline into the marker file at the root of the weft worktree at weftPath.
// It then commits that one path under subject on the branch checked out there.
// It holds the weft write lock for the write and the commit, pushes nothing, and returns the commit's SHA.
// The write goes through an os.Root at weftPath,
// so a marker path replaced by a link cannot redirect it out of the worktree.
// When the branch already holds the same bytes it commits nothing and returns an empty SHA.
// weft is the handle on weftPath.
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

// committedMarker reads the marker file at the root of rev's tree in the repository at repoDir, through git objects only.
// An absent file reports found false.
// A file that is blank after trimming reports found true with an empty marker,
// so each caller decides what a blank record means.
// repo is the handle on repoDir.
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

// treeAnchor answers the anchor of the branch at rev in the repository at repoDir.
// A committed marker that is not blank is the answer.
// Without one, the answer is the shallowest directory of rev's tree that holds one of names.
// It is "." when the root holds one, and a tie at one depth goes to the byte-wise smaller path.
// A tree holding none of names answers fallback.
// A committed marker that is no usable anchor is an error naming it.
// repo is the handle on repoDir.
func treeAnchor(repo *gitrepo.Repo, repoDir, rev string, names []string, fallback string) (string, error) {
	marker, found, err := committedMarker(repo, repoDir, rev)
	if err != nil {
		return "", err
	}
	facts := fabriccore.TreeAnchorFacts{MarkerFound: found, Marker: marker, Names: names, Fallback: fallback}
	if found && !fabriccore.BlankMarker(marker) {
		facts.MarkerAnchor, facts.MarkerErr = lymcwd.ValidateAnchorRel(marker)
	} else {
		// A marker that is not blank decides alone, so the tree's directories are listed only without one.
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
// It returns the Location of the pair slug at its own anchor.
// A branch whose committed marker is absent or blank gets an anchor derived from the tree at its tip.
// The derivation takes names as the wired names.
// A branch that carries a marker keeps it.
// weft is the handle on weftPath.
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
