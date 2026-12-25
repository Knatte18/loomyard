// anchoredrecords.go holds AnchoredRecords, the read-only reader of the records repository by anchor-relative path.
// It reads files, directories and history at any revision, and writes nothing.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// AnchoredRecords reads the records repository at a revision, by slash paths relative to that revision's anchor.
// A revision's anchor is the one its tree records.
// A tree that records none is read under the hub's anchor, or at its root when only the root holds a records directory.
// Every revision is a full commit SHA.
// It is not safe for concurrent use.
type AnchoredRecords struct {
	repo        *gitrepo.Repo
	recordsRoot string
	hubAnchor   string
	// anchors holds the anchor of each revision read so far.
	anchors map[string]string
}

// NewAnchoredRecords returns a reader of the records repository at recordsRoot.
// hubAnchor is the anchor of the hub's prime worktree, "." for the repository root.
func NewAnchoredRecords(recordsRoot, hubAnchor string) *AnchoredRecords {
	return &AnchoredRecords{
		repo:        newSnapshotReader("", nil).repo(recordsRoot),
		recordsRoot: recordsRoot,
		hubAnchor:   hubAnchor,
		anchors:     map[string]string{},
	}
}

// repoPath returns the repository-relative slash path of the anchor-relative relPath at rev.
func (r *AnchoredRecords) repoPath(rev, relPath string) (string, error) {
	anchor, known := r.anchors[rev]
	if !known {
		marker, found, err := committedMarker(r.repo, r.recordsRoot, rev)
		if err != nil {
			return "", err
		}
		if found && !fabriccore.BlankMarker(marker) {
			if anchor, err = lymcwd.ValidateAnchorRel(marker); err != nil {
				return "", fmt.Errorf("the committed %s at %s in %s is unusable: %w", lymcwd.AnchorFileName, rev, r.recordsRoot, err)
			}
		} else if anchor, err = r.unmarkedAnchor(rev); err != nil {
			return "", err
		}
		r.anchors[rev] = anchor
	}
	return fabriccore.AnchorJoin(filepath.ToSlash(anchor), relPath), nil
}

// unmarkedAnchor returns the anchor of a revision that records none.
// It is "." when its tree holds a records directory at the root and none under the hub's anchor.
// Every other revision gets the hub's anchor.
func (r *AnchoredRecords) unmarkedAnchor(rev string) (string, error) {
	if r.hubAnchor == "." {
		return r.hubAnchor, nil
	}
	underHubAnchor, err := r.repo.SubdirsAtRevision(rev, filepath.ToSlash(r.hubAnchor))
	if err != nil {
		return "", err
	}
	if slices.Contains(underHubAnchor, lymdirs.LymDirName) {
		return r.hubAnchor, nil
	}
	atRoot, err := r.repo.SubdirsAtRevision(rev, "")
	if err != nil {
		return "", err
	}
	if slices.Contains(atRoot, lymdirs.LymDirName) {
		return ".", nil
	}
	return r.hubAnchor, nil
}

// FileAtRevision returns the contents of relPath at rev.
// A path rev does not hold gives an error wrapping gitrepo.ErrPathNotAtRevision.
func (r *AnchoredRecords) FileAtRevision(rev, relPath string) ([]byte, error) {
	repoPath, err := r.repoPath(rev, relPath)
	if err != nil {
		return nil, err
	}
	return r.repo.FileAtRevision(rev, repoPath)
}

// FilesInDirAtRevision returns the sorted names of the regular files directly in dir at rev, none for an absent dir.
func (r *AnchoredRecords) FilesInDirAtRevision(rev, dir string) ([]string, error) {
	repoDir, err := r.repoPath(rev, dir)
	if err != nil {
		return nil, err
	}
	return r.repo.FilesInDirAtRevision(rev, repoDir)
}

// FilesUnderDirAtRevision returns the sorted regular files in dir's whole subtree at rev, none for an absent dir.
// Each is a slash path relative to dir.
func (r *AnchoredRecords) FilesUnderDirAtRevision(rev, dir string) ([]string, error) {
	repoDir, err := r.repoPath(rev, dir)
	if err != nil {
		return nil, err
	}
	return r.repo.FilesUnderDirAtRevision(rev, repoDir)
}

// SubdirsAtRevision returns the sorted names of the directories directly in dir at rev, none for an absent dir.
func (r *AnchoredRecords) SubdirsAtRevision(rev, dir string) ([]string, error) {
	repoDir, err := r.repoPath(rev, dir)
	if err != nil {
		return nil, err
	}
	return r.repo.SubdirsAtRevision(rev, repoDir)
}

// TreeEntriesUnderDirAtRevision returns every non-directory entry in dir's whole subtree at rev, sorted by path.
// Each entry's path is relative to dir, and an absent dir gives none.
func (r *AnchoredRecords) TreeEntriesUnderDirAtRevision(rev, dir string) ([]gitrepo.TreeEntry, error) {
	repoDir, err := r.repoPath(rev, dir)
	if err != nil {
		return nil, err
	}
	return r.repo.TreeEntriesUnderDirAtRevision(rev, repoDir)
}

// Log returns the commits reachable from tip that q keeps, newest first.
// The query's path prefix and each commit's changed paths are relative to the anchor of tip,
// so a prefix finds no commit made under another anchor.
func (r *AnchoredRecords) Log(tip string, q gitrepo.LogQuery) ([]gitrepo.LogCommit, error) {
	if q.PathPrefix == "" {
		return r.repo.Log(tip, q)
	}
	anchored := q.PathPrefix
	repoPrefix, err := r.repoPath(tip, anchored)
	if err != nil {
		return nil, err
	}
	q.PathPrefix = repoPrefix
	commits, err := r.repo.Log(tip, q)
	if err != nil {
		return nil, err
	}
	anchorPrefix := strings.TrimSuffix(repoPrefix, anchored)
	for _, commit := range commits {
		for i, changed := range commit.Paths {
			commit.Paths[i] = strings.TrimPrefix(changed, anchorPrefix)
		}
	}
	return commits, nil
}
