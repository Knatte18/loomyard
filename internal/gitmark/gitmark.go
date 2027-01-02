// Package gitmark records what a git worktree holds at one moment and names what changed between two such marks.
// It answers what happened to a worktree without reading the commands that ran in between.
//
// A Mark holds the worktree's HEAD, index and working tree, the repository's local branches, tags and stash,
// and the head its branch has on origin.
// Worktrees of one repository share their refs, so a Change of a branch, a tag or the stash names the ref:
// another worktree may have made it, and the caller decides whom it belongs to.
//
// SplitPassing tells the untracked files that came and went from every other change.
package gitmark

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

const (
	branchPrefix = "refs/heads/"
	tagPrefix    = "refs/tags/"
	stashRef     = "refs/stash"
	originRemote = "origin"
)

// maxNamedPaths bounds the paths a working-tree change lists by name.
const maxNamedPaths = 5

// Mark is what a git worktree held at one moment.
type Mark struct {
	// Branch is the short name of the branch HEAD names, empty for a detached HEAD.
	Branch string `json:"branch,omitempty"`
	Head   string `json:"head"`
	// Index is a digest of the index's entries, empty when IndexError is set.
	Index string `json:"index"`
	// IndexError says why the index could not be read.
	IndexError string `json:"indexError,omitempty"`
	// Tree is the git tree of the working tree, untracked files that no ignore rule matches included.
	// It is empty when TreeError is set.
	Tree string `json:"tree"`
	// TreeError says why the working tree could not be read.
	TreeError string `json:"treeError,omitempty"`
	// Refs maps the full name of each local branch and tag, and of the stash, to the object it names.
	Refs map[string]string `json:"refs"`
	// CheckedOut lists the branches some worktree of the repository has checked out.
	CheckedOut []string `json:"checkedOut,omitempty"`
	// OriginRead reports whether Origin was read;
	// it is false with no branch or no remote named origin.
	OriginRead bool `json:"originRead,omitempty"`
	// Origin is the head of Branch on origin, empty when origin has no such branch.
	Origin string `json:"origin,omitempty"`
	// OriginError says why a present origin could not be read.
	OriginError string `json:"originError,omitempty"`
}

// Change is one difference between two marks.
type Change struct {
	// What words the difference for a reader.
	What string
	// Ref is the full name of the branch, tag or stash that changed, a ref every worktree of the repository shares.
	// It is empty for a change of the marked worktree itself or of its branch on origin.
	Ref string
	// CheckedOut reports that Ref is a branch some worktree had checked out in either mark, which that worktree moves.
	CheckedOut bool
	// Origin reports a change of the worktree's branch on origin.
	Origin bool
	// Head reports a change of the marked worktree's HEAD.
	Head bool
	// Paths holds every path a change of the working tree covers, slash-separated and relative to the worktree's root.
	// It is empty for any other change.
	Paths []string
	// Added holds those of Paths that the later mark holds and the earlier one lacks.
	// It is empty when the new paths could not be read.
	Added []string
}

// Take marks the git worktree whose root is dir.
// originDeadline bounds the read of origin.
// An index, a working tree or an origin that cannot be read is noted in the mark, beside the points that were read.
func Take(dir string, originDeadline time.Duration) (Mark, error) {
	repo := gitrepo.New(dir)
	var mark Mark
	var err error
	if mark.Branch, _, err = repo.HeadRef(); err != nil {
		return Mark{}, err
	}
	if mark.Head, err = repo.CurrentSHA(); err != nil {
		return Mark{}, err
	}
	if mark.Index, err = indexDigest(repo); err != nil {
		mark.IndexError = err.Error()
	}
	if mark.Tree, err = repo.WorktreeTree(); err != nil {
		mark.TreeError = err.Error()
	}
	tips, err := repo.RefTips(branchPrefix, tagPrefix, stashRef)
	if err != nil {
		return Mark{}, err
	}
	mark.Refs = make(map[string]string, len(tips))
	for _, tip := range tips {
		mark.Refs[tip.Name] = tip.Object
	}
	checkouts, err := repo.BranchCheckouts()
	if err != nil {
		return Mark{}, err
	}
	for _, checkout := range checkouts {
		if checkout.WorktreePath != "" {
			mark.CheckedOut = append(mark.CheckedOut, checkout.Name)
		}
	}
	if err := mark.readOrigin(repo, originDeadline); err != nil {
		mark.OriginError = err.Error()
	}
	return mark, nil
}

// readOrigin sets the mark's origin head.
func (m *Mark) readOrigin(repo *gitrepo.Repo, deadline time.Duration) error {
	if m.Branch == "" {
		return nil
	}
	remotes, err := repo.RemoteNames()
	if err != nil || !slices.Contains(remotes, originRemote) {
		return err
	}
	ref := branchPrefix + m.Branch
	listing, err := repo.ListRemote(originRemote, gitrepo.RemoteQuery{Patterns: []string{ref}, Deadline: deadline})
	if err != nil {
		return err
	}
	m.Origin, _ = listing.Tip(ref)
	m.OriginRead = true
	return nil
}

// indexDigest returns a digest of the entries of repo's index.
// It leaves out the file times the index file also holds, which a reading git command may refresh.
func indexDigest(repo *gitrepo.Repo) (string, error) {
	entries, err := indexEntries(repo)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	for _, entry := range entries {
		fmt.Fprintf(digest, "%s %s %s\x00", entry.Mode, entry.Blob, entry.Path)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// indexEntries returns the entries of repo's index.
func indexEntries(repo *gitrepo.Repo) ([]gitrepo.IndexEntry, error) {
	gitDir, err := repo.GitDir()
	if err != nil {
		return nil, err
	}
	return repo.IndexEntriesIn(filepath.Join(gitDir, "index"), nil)
}

// Compare names each difference between two marks of the worktree at dir, before taken ahead of after.
// A working-tree path that ignored reports true for is left out;
// paths are slash-separated and relative to dir.
// The branch either mark's HEAD names is left out, since the change of HEAD covers it.
// So is a head of origin that only took in commits of the worktree's own branch.
// The index or the working tree is compared only when both marks read it.
func Compare(dir string, before, after Mark, ignored func(path string) bool) ([]Change, error) {
	repo := gitrepo.New(dir)
	var changes []Change
	if before.Branch != after.Branch || before.Head != after.Head {
		changes = append(changes, Change{What: fmt.Sprintf("HEAD moved from %s to %s", before.describeHead(), after.describeHead()), Head: true})
	}
	if before.IndexError == "" && after.IndexError == "" && before.Index != after.Index {
		changes = append(changes, Change{What: "the index changed"})
	}
	if before.TreeError == "" && after.TreeError == "" && before.Tree != after.Tree {
		paths, err := repo.ChangedPaths(before.Tree, after.Tree, gitrepo.DiffQuery{})
		if err != nil {
			return nil, err
		}
		if paths = slices.DeleteFunc(paths, ignored); len(paths) > 0 {
			added, err := repo.ChangedPaths(before.Tree, after.Tree, gitrepo.DiffQuery{Filter: "A"})
			// The new paths only refine a change that is already found, so failing to read them must not drop it.
			if err != nil {
				added = nil
			}
			changes = append(changes, treeChange(paths, added))
		}
	}
	changes = append(changes, refChanges(before, after)...)
	moved, err := originMoved(repo, before, after)
	if err != nil {
		// A failed check of origin must not drop the changes that are already found.
		if len(changes) > 0 {
			return changes, nil
		}
		return nil, err
	}
	if moved {
		changes = append(changes, Change{What: fmt.Sprintf("branch %s on origin %s", after.Branch, describeMove(before.Origin, after.Origin)), Origin: true})
	}
	return changes, nil
}

// treeChange returns the change of the working tree that covers paths.
// added holds the paths that are new, and may hold others that the change does not cover.
func treeChange(paths, added []string) Change {
	change := Change{What: "the working tree changed: " + NameSome(paths), Paths: paths}
	for _, path := range paths {
		if slices.Contains(added, path) {
			change.Added = append(change.Added, path)
		}
	}
	return change
}

// SplitPassing takes out of changes, found at dir between start and end, the untracked files that came and went.
// passed holds the path of each file that neither start nor end holds and the index does not track, sorted.
// lasting holds changes without those paths.
// Nothing passed when HEAD, the index or a tracked file differs between start and end, or a mark could not read them.
// end is the present state of the worktree.
// A path that ignored reports true for is no tracked file.
func SplitPassing(dir string, changes []Change, start, end Mark, ignored func(path string) bool) (lasting []Change, passed []string, err error) {
	unread := start.IndexError != "" || start.TreeError != "" || end.IndexError != "" || end.TreeError != ""
	if unread || start.Branch != end.Branch || start.Head != end.Head || start.Index != end.Index {
		return changes, nil, nil
	}
	repo := gitrepo.New(dir)
	entries, err := indexEntries(repo)
	if err != nil {
		return nil, nil, err
	}
	tracked := make(map[string]bool, len(entries))
	for _, entry := range entries {
		tracked[entry.Path] = true
	}
	differing, err := repo.ChangedPaths(start.Tree, end.Tree, gitrepo.DiffQuery{})
	if err != nil {
		return nil, nil, err
	}
	if slices.ContainsFunc(differing, func(path string) bool { return tracked[path] && !ignored(path) }) {
		return changes, nil, nil
	}
	startFiles, err := repo.TreeFiles(start.Tree)
	if err != nil {
		return nil, nil, err
	}
	heldAtStart := make(map[string]bool, len(startFiles))
	for _, file := range startFiles {
		heldAtStart[file.Path] = true
	}
	differs := make(map[string]bool, len(differing))
	for _, path := range differing {
		differs[path] = true
	}
	for _, change := range changes {
		var left []string
		for _, path := range change.Paths {
			if tracked[path] || differs[path] || heldAtStart[path] {
				left = append(left, path)
			} else {
				passed = append(passed, path)
			}
		}
		switch {
		case len(left) == len(change.Paths):
			lasting = append(lasting, change)
		case len(left) > 0:
			lasting = append(lasting, treeChange(left, change.Added))
		}
	}
	slices.Sort(passed)
	return lasting, slices.Compact(passed), nil
}

// describeHead words where the mark's HEAD stood.
func (m Mark) describeHead() string {
	if m.Branch == "" {
		return "detached at " + shortObject(m.Head)
	}
	return m.Branch + " at " + shortObject(m.Head)
}

// refChanges names each branch, tag and stash that differs between the marks, sorted by ref.
func refChanges(before, after Mark) []Change {
	names := maps.Clone(before.Refs)
	if names == nil {
		names = map[string]string{}
	}
	maps.Copy(names, after.Refs)
	var changes []Change
	for _, name := range slices.Sorted(maps.Keys(names)) {
		was, is := before.Refs[name], after.Refs[name]
		branch, isBranch := strings.CutPrefix(name, branchPrefix)
		if was == is || isBranch && (branch == before.Branch || branch == after.Branch) {
			continue
		}
		checkedOut := isBranch && (slices.Contains(before.CheckedOut, branch) || slices.Contains(after.CheckedOut, branch))
		label := "the stash"
		if isBranch {
			label = "branch " + branch
		} else if tag, isTag := strings.CutPrefix(name, tagPrefix); isTag {
			label = "tag " + tag
		}
		changes = append(changes, Change{What: label + " " + describeMove(was, is), Ref: name, CheckedOut: checkedOut})
	}
	return changes
}

// originMoved reports whether origin's head of the branch changed otherwise than by taking in the branch's own commits.
func originMoved(repo *gitrepo.Repo, before, after Mark) (bool, error) {
	if !before.OriginRead || !after.OriginRead || before.Branch != after.Branch || before.Origin == after.Origin {
		return false, nil
	}
	if after.Origin == "" {
		return true, nil
	}
	own, err := isKnownAncestor(repo, after.Origin, after.Head)
	if err != nil || !own {
		return true, err
	}
	if before.Origin == "" {
		return false, nil
	}
	forward, err := isKnownAncestor(repo, before.Origin, after.Origin)
	return !forward, err
}

// isKnownAncestor reports whether ancestor is a commit the repository holds and lies in the history of descendant.
func isKnownAncestor(repo *gitrepo.Repo, ancestor, descendant string) (bool, error) {
	known, err := repo.HasCommit(ancestor)
	if err != nil || !known {
		return false, err
	}
	return repo.IsAncestor(ancestor, descendant)
}

// describeMove words the move of a ref from object was to object is, either empty when the ref did not exist.
func describeMove(was, is string) string {
	switch {
	case was == "":
		return "was created at " + shortObject(is)
	case is == "":
		return "was deleted, it was at " + shortObject(was)
	}
	return "moved from " + shortObject(was) + " to " + shortObject(is)
}

// shortObject returns the leading characters of a full object name.
func shortObject(object string) string {
	return object[:min(12, len(object))]
}

// NameSome lists the first of paths and counts the rest.
func NameSome(paths []string) string {
	if len(paths) <= maxNamedPaths {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:maxNamedPaths], ", "), len(paths)-maxNamedPaths)
}
