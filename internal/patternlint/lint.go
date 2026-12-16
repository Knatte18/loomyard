// lint.go reads the PATTERN overview at a base and in the working tree and hands both to the headroom check.
// It also reads the size merges of the parent left the overview at.

package patternlint

import (
	"bytes"
	"fmt"
	"path"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/pattern"
)

// overviewPath is the overview's file name in the directory that holds it.
const overviewPath = "PATTERN.md"

// WayForward is the remedy a headroom finding carries, telling the author how to bring the overview back under the line.
const WayForward = "cut the named bytes from PATTERN.md, moving detail into the entries' background files"

// Base is what a branch's growth of the overview is measured from.
type Base struct {
	// Overview is the overview's content at the base commit, nil when it is absent there.
	Overview []byte
	// MergedBytes is the size the branch's latest merge of its parent left the overview at.
	// The bytes the branch was already over its limit before that merge are taken off, only those the merge still holds.
	// It is 0 when the branch merged no parent since it forked.
	MergedBytes int
}

// Lint reports growth of the overview past the headroom line in worktree's working tree.
// anchorPath is the worktree's anchor, where the overview is read first; the worktree root is read when it holds none.
// It measures from the commit base, or from HEAD when base is empty.
// The bool result is false when there is no finding; a git or read error is returned as an error, never as a finding.
func Lint(worktree, anchorPath, base string) (pattern.Finding, bool, error) {
	if base == "" {
		base = "HEAD"
	}
	from, err := BaseAt(worktree, anchorPath, base)
	if err != nil {
		return pattern.Finding{}, false, err
	}
	head, err := readOverview(worktree, anchorPath, "")
	if err != nil {
		return pattern.Finding{}, false, err
	}
	finding, found := pattern.Headroom(from.Overview, head, from.MergedBytes)
	return finding, found, nil
}

// BaseAt returns what the growth of worktree's branch since revision is measured from.
// anchorPath is the worktree's anchor, where the overview is read first; the worktree root is read when it holds none.
// An empty revision is an error, since the working tree is no base to read.
func BaseAt(worktree, anchorPath, revision string) (Base, error) {
	if revision == "" {
		return Base{}, fmt.Errorf("patternlint: no revision to read %s at; the working tree is not a base", overviewPath)
	}
	overview, err := readOverview(worktree, anchorPath, revision)
	if err != nil {
		return Base{}, err
	}
	merged, err := mergedBytes(worktree, anchorPath, revision, "HEAD")
	if err != nil {
		return Base{}, err
	}
	return Base{Overview: overview, MergedBytes: merged}, nil
}

// parentMerge is a merge of the parent into a branch.
type parentMerge struct {
	// commit is the merge, branchTip the branch's commit before it and parentTip the parent commit it merged.
	commit, branchTip, parentTip string
}

// mergedBytes returns the size the latest merge of the parent between base and tip left the overview at.
// The bytes the branch was over its limit before that merge are taken off, but only those the merge still holds,
// so a merge never clears growth the branch had to cut anyway, and never asks for bytes the merge already cut.
// It returns 0 when no such merge exists.
func mergedBytes(worktree, anchorPath, base, tip string) (int, error) {
	merge, found, err := latestParentMerge(worktree, base, tip)
	if err != nil || !found {
		return 0, err
	}
	fork, err := gitrepo.New(worktree).MergeBase(merge.branchTip, merge.parentTip)
	if err != nil {
		return 0, fmt.Errorf("patternlint: read the fork point of the merge %s: %w", merge.commit, err)
	}
	atFork, err := readOverview(worktree, anchorPath, fork)
	if err != nil {
		return 0, err
	}
	earlierMerged, err := mergedBytes(worktree, anchorPath, fork, merge.branchTip)
	if err != nil {
		return 0, err
	}
	before, err := readOverview(worktree, anchorPath, merge.branchTip)
	if err != nil {
		return 0, err
	}
	after, err := readOverview(worktree, anchorPath, merge.commit)
	if err != nil {
		return 0, err
	}
	atParent, err := readOverview(worktree, anchorPath, merge.parentTip)
	if err != nil {
		return 0, err
	}
	// The merge may have cut some of the branch's own growth; only what it still holds counts as excess.
	own := min(len(before), len(atFork)+len(after)-len(atParent))
	excess := max(0, own-pattern.HeadroomLimit(atFork, earlierMerged))
	return len(after) - excess, nil
}

// latestParentMerge returns the newest merge on tip's first-parent line since base whose merged commit base holds.
// base lies on the parent, so a merge of any other branch is not one, and its growth stays the branch's own.
func latestParentMerge(worktree, base, tip string) (parentMerge, bool, error) {
	listing, err := gitexec.Run([]string{"rev-list", "--first-parent", "--merges", "--parents", base + ".." + tip}, worktree)
	if err != nil {
		return parentMerge{}, false, fmt.Errorf("patternlint: list the merges between %s and %s: %w", base, tip, err)
	}
	repo := gitrepo.New(worktree)
	for line := range strings.Lines(listing) {
		// A line is the merge followed by its parents, the branch's own commit first.
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		merge := parentMerge{commit: fields[0], branchTip: fields[1], parentTip: fields[2]}
		onParent, err := repo.IsAncestor(merge.parentTip, base)
		if err != nil {
			return parentMerge{}, false, fmt.Errorf("patternlint: check which branch the merge %s took in: %w", merge.commit, err)
		}
		if onParent {
			return merge, true, nil
		}
	}
	return parentMerge{}, false, nil
}

// readOverview returns the overview's bytes at revision, or from the working tree when revision is empty.
// Each side reads the overview at the anchor, and at the worktree root when the anchor holds none.
// An overview absent from both answers nil, and every CRLF in the result is turned into LF.
func readOverview(worktree, anchorPath, revision string) ([]byte, error) {
	if revision == "" {
		data, err := pattern.ReadOverview(anchorPath, worktree)
		if err != nil {
			return nil, fmt.Errorf("patternlint: %w", err)
		}
		return bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), nil
	}
	for _, dir := range pattern.TreeDirs(anchorPath, worktree) {
		treePath := path.Join(dir, overviewPath)
		listing, err := gitexec.Run([]string{"ls-tree", revision, "--", treePath}, worktree)
		if err != nil {
			return nil, fmt.Errorf("patternlint: list %s at %s: %w", treePath, revision, err)
		}
		if listing == "" {
			continue
		}
		shown, err := gitexec.Run([]string{"show", revision + ":" + treePath}, worktree)
		if err != nil {
			return nil, fmt.Errorf("patternlint: read %s at %s: %w", treePath, revision, err)
		}
		return bytes.ReplaceAll([]byte(shown), []byte("\r\n"), []byte("\n")), nil
	}
	return nil, nil
}
