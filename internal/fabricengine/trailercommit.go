// trailercommit.go holds the weft commit seams that carry git trailers,
// and the reads of trailer commits and anchored files.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// CommitAnchoredPathsWithTrailers commits the anchor-relative relPaths on the weft.
// The message is msg followed by a trailer block of the warp HEAD as Warp-SHA, then one line per trailer.
// An invalid trailer is refused before anything is staged.
// With nothing staged, committed is false.
func CommitAnchoredPathsWithTrailers(rec *Mutations, l *lymcwd.Location, relPaths []string, msg string, trailers []fabriclayout.Trailer, opts SyncOptions) (sha string, committed bool, err error) {
	for _, trailer := range trailers {
		if err := fabriccore.ValidateTrailer(trailer); err != nil {
			return "", false, err
		}
	}
	if opts.SkipGit || len(relPaths) == 0 {
		return "", false, nil
	}

	message, err := messageWithTrailers(l, msg, trailers)
	if err != nil {
		return "", false, err
	}
	return CommitAnchoredPaths(rec, l, relPaths, message, opts)
}

// messageWithTrailers returns msg followed by its trailer block, which leaves out Warp-SHA while the warp has no commit.
// The trailers must already be validated.
func messageWithTrailers(l *lymcwd.Location, msg string, trailers []fabriclayout.Trailer) (string, error) {
	f, err := Open(l)
	if err != nil {
		return "", err
	}
	warpSHA, unborn, err := f.warpHeadSHA()
	if err != nil {
		return "", fmt.Errorf("fabricengine: read the warp HEAD for the trailer block: %w", err)
	}
	message, _, err := fabriccore.CommitWeftMessage(msg, warpSHA, unborn, nil, trailers)
	return message, err
}

// recordsFirstParentLine returns the records repo handle and the first-parent SHAs from HEAD, newest first.
// A records branch with no commit yields no SHAs and no error.
func recordsFirstParentLine(reader *snapshotReader, l *lymcwd.Location) (*gitrepo.Repo, []string, error) {
	repo := reader.repo(RecordsWorktree(l))
	head, err := repo.CurrentSHA()
	if err != nil {
		if errors.Is(err, gitrepo.ErrNoCommits) {
			return repo, nil, nil
		}
		return nil, nil, fmt.Errorf("fabricengine: resolve the weft HEAD: %w", err)
	}
	line, err := repo.FirstParentSHAs(head)
	if err != nil {
		return nil, nil, fmt.Errorf("fabricengine: walk the weft history: %w", err)
	}
	return repo, line, nil
}

// TrailerCommits returns every first-parent commit of the records branch whose message carries key.
// The commits come newest first, each with the key's last value and its Warp-SHA value.
// The walk follows first parents, so a merge's side branches are not read.
// A records branch with no commit yet returns nil and no error.
func TrailerCommits(l *lymcwd.Location, key string) ([]fabriclayout.TrailerCommit, error) {
	repo, line, err := recordsFirstParentLine(newSnapshotReader(l.HubPath, nil), l)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: list commits for trailer %q: %w", key, err)
	}
	if len(line) == 0 {
		return nil, nil
	}
	carriers, err := repo.FirstParentMessagesContaining(line[0], key+":")
	if err != nil {
		return nil, fmt.Errorf("fabricengine: list commits for trailer %q: %w", key, err)
	}

	positions := fabriccore.FirstParentPositions(line)
	var found []fabriclayout.TrailerCommit
	for _, commit := range carriers {
		value, ok := fabriccore.TrailerValue(commit.Message, key)
		if !ok {
			continue
		}
		warpSHA, _ := fabriccore.TrailerValue(commit.Message, fabriclayout.WarpSHATrailerKey)
		found = append(found, fabriclayout.TrailerCommit{SHA: commit.SHA, Value: value, CodeHead: warpSHA, Position: positions[commit.SHA]})
	}
	return found, nil
}

// FindTrailerCommit returns the newest commit whose message carries key when newest is true, and the oldest otherwise.
// found is false when no commit carries the key.
func FindTrailerCommit(l *lymcwd.Location, key string, newest bool) (fabriclayout.TrailerCommit, bool, error) {
	found, err := TrailerCommits(l, key)
	if err != nil {
		return fabriclayout.TrailerCommit{}, false, err
	}
	if len(found) == 0 {
		return fabriclayout.TrailerCommit{}, false, nil
	}
	if newest {
		return found[0], true, nil
	}
	return found[len(found)-1], true, nil
}

// RecordsCommitIsAfter reports whether rev is a proper ancestor of the records commit sha.
// It is read-only, so the Fabric Git Invariant exempts it from the commit seam.
func RecordsCommitIsAfter(l *lymcwd.Location, rev, sha string) (bool, error) {
	if rev == sha {
		return false, nil
	}
	after, err := newSnapshotReader(l.HubPath, nil).repo(RecordsWorktree(l)).IsAncestor(rev, sha)
	if err != nil {
		return false, fmt.Errorf("fabricengine: compare the records commits %s and %s: %w", rev, sha, err)
	}
	return after, nil
}

// AnchoredFileAt returns the anchor-relative relPath as stored in the weft commit rev, unaffected by any later change.
// found is false with a nil error when the path is absent at rev; an invalid rev is an error.
func AnchoredFileAt(l *lymcwd.Location, rev, relPath string) ([]byte, bool, error) {
	scoped := filepath.ToSlash(fabriclayout.ScopedPathspec(l.AnchorRel, []string{relPath})[0])
	data, err := newSnapshotReader(l.HubPath, nil).repo(RecordsWorktree(l)).FileAtRevision(rev, scoped)
	if err != nil {
		if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("fabricengine: read %s at %s: %w", relPath, rev, err)
	}
	return data, true, nil
}
