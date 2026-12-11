// anchortarget.go judges what a change of a worktree's anchor starts from.

package fabricengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// warpCostNote is what a refusal tells the operator about the warp change it asks for.
const warpCostNote = "a code commit on the checked-out warp branch, shared by every machine that checks it out"

// validateAnchorTarget refuses a target anchor the pair's warp checkout cannot hold.
// It reads the warp checkout through reader and changes nothing.
func validateAnchorTarget(reader *snapshotReader, pair *lymcwd.Location, target string, names []string) error {
	anchor, err := lymcwd.ValidateAnchorRel(target)
	if err != nil {
		return fmt.Errorf("%w; choose another directory of the warp checkout", err)
	}
	warp := WorktreePath(pair, pair.WorktreeName)

	if anchor != "." {
		reserved := slices.Concat(names, []string{lymdirs.DotLymDirName, scratchDirName}, fabriclayout.HubReservedNames())
		prefix := warp
		for _, segment := range strings.Split(filepath.ToSlash(anchor), "/") {
			prefix = filepath.Join(prefix, segment)
			isLink, err := fslink.IsLink(prefix)
			if err != nil {
				return fmt.Errorf("inspect %s: %w", prefix, err)
			}
			if refusal := fabriccore.AnchorSegmentRefusal(anchor, segment, prefix, reserved, isLink); refusal != "" {
				return errors.New(refusal)
			}
		}
		if err := requireTrackedAnchorDir(reader.repo(warp), warp, anchor); err != nil {
			return err
		}
	}

	for _, name := range names {
		path := filepath.Join(warp, anchor, name)
		isLink, err := fslink.IsLink(path)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", path, err)
		}
		if isLink {
			continue
		}
		if _, statErr := os.Lstat(path); statErr == nil {
			return fmt.Errorf("the warp checkout holds a real %s at %s, which a junction cannot be wired over; move it out of %s in the warp checkout and commit that (%s), then run the verb again",
				name, path, anchor, warpCostNote)
		}
	}
	return nil
}

// requireTrackedAnchorDir refuses an anchor the warp checkout at warp does not track as a directory at HEAD.
func requireTrackedAnchorDir(repo *gitrepo.Repo, warp, anchor string) error {
	tracked, err := warpDirTracked(repo, warp, "HEAD", anchor)
	if err != nil || tracked {
		return err
	}
	if upstream, hasUpstream, err := upstreamSHAAt(repo, warp); err != nil {
		return err
	} else if hasUpstream {
		if tracked, err := warpDirTracked(repo, warp, upstream, anchor); err != nil {
			return err
		} else if tracked {
			return fmt.Errorf("the directory %s is not tracked at the warp checkout's HEAD, but its fetched upstream tracks it; update the warp checkout by hand to a commit that tracks it (%s), then run the verb again",
				anchor, warpCostNote)
		}
	}
	return fmt.Errorf("the directory %s is tracked neither at the warp checkout's HEAD nor at its fetched upstream; commit the directory in the warp checkout first (%s), then run the verb again",
		anchor, warpCostNote)
}

// warpDirTracked reports whether rev of the warp repository at warp holds anchor as a directory.
func warpDirTracked(repo *gitrepo.Repo, warp, rev, anchor string) (bool, error) {
	tracked, err := repo.TreeHasDir(rev, filepath.ToSlash(anchor))
	if err != nil {
		return false, fmt.Errorf("look for %s at %s in %s: %w", anchor, rev, warp, err)
	}
	return tracked, nil
}

// anchorNamePathspecs returns the slash paths of the wired names under anchor, never `.lym`, which no commit holds.
func anchorNamePathspecs(anchor string, names []string) []string {
	anchor = filepath.ToSlash(anchor)
	var specs []string
	for _, name := range names {
		if name != lymdirs.DotLymDirName {
			specs = append(specs, fabriccore.AnchorJoin(anchor, name))
		}
	}
	return specs
}

// refuseUnsettledMoveSource refuses a weft with an uncommitted change under anchor's wired names or in its marker.
// An untracked path under the wired names counts as a change; `.lym` is excluded because no commit holds it.
func refuseUnsettledMoveSource(weft *gitrepo.Repo, weftPath, slug, anchor string, names []string) error {
	specs := append(anchorNamePathspecs(anchor, names), lymcwd.AnchorFileName)
	for i, spec := range specs {
		specs[i] = ":(literal)" + spec
	}
	changes, err := weft.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll, Pathspec: specs})
	if err != nil {
		return fmt.Errorf("list the uncommitted changes of %s: %w", weftPath, err)
	}
	changedPaths := make([]string, len(changes))
	for i, change := range changes {
		changedPaths[i] = change.Path
	}
	contentPaths, markerChanged := fabriccore.UnsettledMoveSource(changedPaths, lymcwd.AnchorFileName)
	if refusal := fabriccore.UnsettledMoveSourceMessage(slug, anchor, weftPath, lymcwd.AnchorFileName, contentPaths, markerChanged); refusal != "" {
		return errors.New(refusal)
	}
	return nil
}

// refuseUnaccountedMoveChanges refuses to recover the interrupted anchor change of slug from `from` to `to`.
// It refuses while the weft holds a change under the change's paths that the change did not make.
// The recovery would discard that change.
// rerun is the command that finishes the change.
func refuseUnaccountedMoveChanges(weft *gitrepo.Repo, weftPath, slug, from, to, rerun string, names []string) error {
	specs := movePathspecs(from, to, names)
	for i, spec := range specs {
		specs[i] = ":(literal)" + spec
	}
	changes, err := weft.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll, Pathspec: specs})
	if err != nil {
		return fmt.Errorf("list the changes under the anchor change's paths in %s: %w", weftPath, err)
	}
	headFiles, err := weft.TreeFiles("HEAD")
	if err != nil {
		return fmt.Errorf("read what HEAD holds in %s: %w", weftPath, err)
	}
	headBlobs := make(map[string]string, len(headFiles))
	for _, file := range headFiles {
		headBlobs[file.Path] = file.Object
	}
	root, err := os.OpenRoot(weftPath)
	if err != nil {
		return fmt.Errorf("open the weft root %s: %w", weftPath, err)
	}
	defer func() { _ = root.Close() }()

	fromSlash, toSlash := filepath.ToSlash(from), filepath.ToSlash(to)
	moveChanges := make([]fabriccore.MoveChange, len(changes))
	for i, change := range changes {
		moveChanges[i] = fabriccore.MoveChange{Index: change.Index, Worktree: change.Worktree, Path: change.Path, From: change.From}
		source := fabriccore.MoveUnderAnchor(change.Path, toSlash, fromSlash, names, lymcwd.AnchorFileName)
		blob, tracked := headBlobs[source]
		if source == change.Path || !tracked {
			continue
		}
		if moveChanges[i].SameAsSource, err = fileStagesAs(weft, root, change.Path, blob); err != nil {
			return fmt.Errorf("compare %s with %s at HEAD in %s: %w", change.Path, source, weftPath, err)
		}
	}
	unaccounted := fabriccore.UnaccountedMoveChanges(moveChanges, fromSlash, toSlash, names, lymcwd.AnchorFileName)
	if refusal := fabriccore.UnaccountedMoveChangesMessage(slug, weftPath, rerun, unaccounted); refusal != "" {
		return errors.New(refusal)
	}
	return nil
}

// fileStagesAs reports whether the checkout under root holds at rel a file or link that git would stage as blob.
// An absent path and anything else report false.
// repo is the handle on that checkout.
func fileStagesAs(repo *gitrepo.Repo, root *os.Root, rel, blob string) (bool, error) {
	info, err := root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// A link's blob is its target, which hashing the path would follow.
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := root.Readlink(rel)
		if err != nil {
			return false, err
		}
		content, err := repo.Blob(blob)
		return string(content) == target, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	hashed, err := repo.HashFile(rel)
	return hashed == blob, err
}
