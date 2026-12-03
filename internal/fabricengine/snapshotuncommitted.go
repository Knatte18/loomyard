// snapshotuncommitted.go implements SnapshotUncommitted and SnapshotTagged, which set aside uncommitted paths locally.
// The snapshot is one parentless commit in the weft repository.
// Under warp/ it holds the task worktree's uncommitted paths.
// Under weft/ it holds the weft worktree's uncommitted paths outside the record pathspec.
// It is built from loose blobs and `git mktree`, so no branch moves and neither worktree's index is touched.

package fabricengine

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

const (
	// snapshotTaskDir is the top-level directory of a snapshot commit that holds the task worktree's uncommitted paths.
	snapshotTaskDir = "warp"
	// snapshotRecordsDir is the top-level directory of a snapshot commit that holds the weft worktree's uncommitted paths.
	snapshotRecordsDir = "weft"
	// snapshotTagMessage is the message of a snapshot tag; SnapshotTagged finds those tags by their object type.
	snapshotTagMessage = "snapshot of the uncommitted paths of a pair set aside before its local removal"
)

// snapshotEntry is one uncommitted path headed for the snapshot commit.
type snapshotEntry struct {
	// treePath is the slash-separated path inside the snapshot tree, under snapshotTaskDir or snapshotRecordsDir.
	treePath string
	// filePath is the absolute path of the file to snapshot; empty for a deleted path, which is listed without content.
	filePath string
}

// SnapshotUncommitted sets aside the uncommitted paths of slug's pair before a local removal.
// It keeps them under a local annotated `set-aside/<slug>/<sha>` tag,
// and it returns that tag and the paths it holds.
// Untracked paths are included.
// The snapshot is one parentless commit built from loose blobs,
// so it moves no branch and touches neither worktree's index.
// It takes the weft write lock by one attempt,
// and it returns an error wrapping ErrPairBusy, with nothing written, when another writer holds it.
// With nothing uncommitted it writes nothing and returns an empty tag.
// The commit and the tag are recorded in rec, the tag only after it exists.
func (t *Topology) SnapshotUncommitted(rec *Mutations, l *lymcwd.Location, slug string) (tag string, paths []string, err error) {
	reader := newSnapshotReader(l.HubPath, nil)
	weftWorktree := RecordsWorktreePath(l, slug)
	hasWeftWorktree := pathPresent(weftWorktree)
	if hasWeftWorktree {
		lockDir, err := ensureWeftLockDirAt(reader.repo(weftWorktree), weftWorktree)
		if err != nil {
			return "", nil, err
		}
		held, acquired, err := lock.TryAcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
		if err != nil {
			return "", nil, fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
		}
		if !acquired {
			return "", nil, fmt.Errorf("the weft write lock of the pair %q is held by another writer: %w", slug, ErrPairBusy)
		}
		defer func() { _ = held.Release() }()
	}

	var entries []snapshotEntry
	taskWorktree := WorktreePath(l, slug)
	if pathPresent(taskWorktree) && isRegisteredLinkedWorktree(l, taskWorktree) {
		listed, err := uncommittedEntries(reader.repo(taskWorktree), taskWorktree, snapshotTaskDir, nil)
		if err != nil {
			return "", nil, err
		}
		entries = append(entries, listed...)
	}
	if hasWeftWorktree {
		names, err := PathspecNames(ConfigDirs(l))
		if err != nil {
			return "", nil, fmt.Errorf("load the record pathspec: %w", err)
		}
		listed, err := uncommittedEntries(reader.repo(weftWorktree), weftWorktree, snapshotRecordsDir, fabriclayout.ScopedPathspec(l.AnchorRel, names))
		if err != nil {
			return "", nil, err
		}
		entries = append(entries, listed...)
	}
	if len(entries) == 0 {
		return "", nil, nil
	}

	weftRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return "", nil, fmt.Errorf("resolve weft repo root: %w", err)
	}
	weft := reader.repo(weftRoot)
	sha, err := commitSnapshot(rec, weft, weftRoot, slug, entries)
	if err != nil {
		return "", nil, err
	}
	tag, err = snapshotTag(rec, reader, weft, slug, sha)
	if err != nil {
		return "", nil, err
	}
	paths = make([]string, 0, len(entries))
	for _, entry := range entries {
		paths = append(paths, entry.treePath)
	}
	sort.Strings(paths)
	return tag, paths, nil
}

// SnapshotTagged reports whether the weft repository holds an annotated `set-aside/<slug>/` tag of slug.
// A set-aside tag of a replay is lightweight and does not count.
func SnapshotTagged(l *lymcwd.Location, slug string) (bool, error) {
	weftRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return false, fmt.Errorf("resolve weft repo root: %w", err)
	}
	refs, err := newSnapshotReader(l.HubPath, nil).repo(weftRoot).ForEachRef("refs/tags/" + setAsideTagPrefix + slug + "/")
	if err != nil {
		return false, fmt.Errorf("look up the snapshot tags of %q: %w", slug, err)
	}
	for _, ref := range refs {
		if ref.Type == "tag" {
			return true, nil
		}
	}
	return false, nil
}

// uncommittedEntries lists the uncommitted paths of the worktree at dir, untracked ones included, under treeDir.
// A path inside one of the skip pathspec entries, which are relative to dir, is left out.
// repo is the handle on dir.
func uncommittedEntries(repo *gitrepo.Repo, dir, treeDir string, skip []string) ([]snapshotEntry, error) {
	status, err := repo.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll})
	if err != nil {
		return nil, fmt.Errorf("list the uncommitted paths of %s: %w", dir, err)
	}
	statusPaths := make([]string, len(status))
	for i, changed := range status {
		statusPaths[i] = changed.Path
	}
	var entries []snapshotEntry
	for _, uncommitted := range fabriccore.UncommittedPaths(statusPaths, treeDir, skip) {
		entry := snapshotEntry{treePath: uncommitted.TreePath}
		filePath := filepath.Join(dir, filepath.FromSlash(uncommitted.Rel))
		if _, statErr := os.Lstat(filePath); statErr == nil {
			entry.filePath = filePath
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// snapshotTreeNode is one directory of the snapshot tree being assembled.
type snapshotTreeNode struct {
	// blobs maps a file name to its tree entry fields: mode and blob SHA.
	blobs map[string][2]string
	dirs  map[string]*snapshotTreeNode
}

func newSnapshotTreeNode() *snapshotTreeNode {
	return &snapshotTreeNode{blobs: map[string][2]string{}, dirs: map[string]*snapshotTreeNode{}}
}

// commitSnapshot writes the blobs of entries into repo, the repository at repoRoot, and assembles them into a tree.
// It commits the tree with no parent, records the commit in rec, and returns the commit's SHA.
func commitSnapshot(rec *Mutations, repo *gitrepo.Repo, repoRoot, slug string, entries []snapshotEntry) (string, error) {
	root := newSnapshotTreeNode()
	for _, entry := range entries {
		if entry.filePath == "" {
			continue
		}
		mode, blob, err := writeSnapshotBlob(repo, entry.filePath)
		if err != nil {
			return "", err
		}
		node := root
		dirs := strings.Split(path.Dir(entry.treePath), "/")
		for _, dir := range dirs {
			child, ok := node.dirs[dir]
			if !ok {
				child = newSnapshotTreeNode()
				node.dirs[dir] = child
			}
			node = child
		}
		node.blobs[path.Base(entry.treePath)] = [2]string{mode, blob}
	}
	treeSHA, err := writeSnapshotTree(repo, root)
	if err != nil {
		return "", err
	}
	sha, err := repo.WriteCommitTree(treeSHA, nil, "snapshot of the uncommitted paths of "+slug)
	if err != nil {
		return "", fmt.Errorf("commit the snapshot of %q: %w", slug, err)
	}
	rec.Append(fabriclayout.KindCommitCreated, repoRoot, sha)
	return sha, nil
}

// writeSnapshotBlob writes the content of the file or symlink at filePath into repo,
// and it returns its tree mode and blob SHA.
func writeSnapshotBlob(repo *gitrepo.Repo, filePath string) (mode, blob string, err error) {
	info, err := os.Lstat(filePath)
	if err != nil {
		return "", "", fmt.Errorf("read %s for the snapshot: %w", filePath, err)
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(filePath)
		if err != nil {
			return "", "", fmt.Errorf("read the link %s for the snapshot: %w", filePath, err)
		}
		mode = "120000"
		blob, err = repo.WriteBlob([]byte(target))
		if err != nil {
			return "", "", fmt.Errorf("write the link %s into the snapshot: %w", filePath, err)
		}
	default:
		mode = "100644"
		if info.Mode()&0o111 != 0 {
			mode = "100755"
		}
		blob, err = repo.WriteFileBlob(filePath)
		if err != nil {
			return "", "", fmt.Errorf("write %s into the snapshot: %w", filePath, err)
		}
	}
	return mode, blob, nil
}

// writeSnapshotTree writes node and every directory under it into repo, bottom up,
// and it returns node's tree SHA.
func writeSnapshotTree(repo *gitrepo.Repo, node *snapshotTreeNode) (string, error) {
	var entries []gitrepo.TreeObjectEntry
	for name, child := range node.dirs {
		sha, err := writeSnapshotTree(repo, child)
		if err != nil {
			return "", err
		}
		entries = append(entries, gitrepo.TreeObjectEntry{Mode: "040000", Object: sha, Name: name})
	}
	for name, fields := range node.blobs {
		entries = append(entries, gitrepo.TreeObjectEntry{Mode: fields[0], Object: fields[1], Name: name})
	}
	tree, err := repo.WriteTree(entries)
	if err != nil {
		return "", fmt.Errorf("write a snapshot tree: %w", err)
	}
	return tree, nil
}

// snapshotTag puts the local annotated tag `set-aside/<slug>/<short sha>` on sha and returns its name.
// The tag is marked as a snapshot by its message, and a tag already on sha is kept.
// It appends KindTagCreated once the tag exists: the target is the repository root, the detail the tag name.
// The tag is made in repo's common directory, opened through reader.
func snapshotTag(rec *Mutations, reader *snapshotReader, repo *gitrepo.Repo, slug, sha string) (string, error) {
	tag := fabriccore.SetAsideTagName(setAsideTagPrefix, slug, sha)
	commonDir, err := repo.CommonDir()
	if err != nil {
		return "", fmt.Errorf("tag snapshot commit %s: %w", sha, err)
	}
	_, exists, err := repo.RefObject("refs/tags/" + tag)
	if err != nil {
		return "", fmt.Errorf("look up snapshot tag %q: %w", tag, err)
	}
	if !exists {
		if err := reader.repo(commonDir).CreateAnnotatedTag(tag, sha, snapshotTagMessage); err != nil {
			return "", fmt.Errorf("create snapshot tag %q at %s: %w", tag, sha, err)
		}
	}
	rec.Append(fabriclayout.KindTagCreated, filepath.Dir(commonDir), tag)
	return tag, nil
}
