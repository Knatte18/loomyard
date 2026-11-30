// addpreflight.go holds the rules an add applies before it makes anything:
// the parent it may fork from, the branch another worktree holds and the anchor a new pair moves to.

package fabriccore

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// AddParentFacts is what is read of the pair an add was asked to fork from.
type AddParentFacts struct {
	// Parent is the slug the caller named, and ParentPath where its code worktree would stand.
	Parent     string
	ParentPath string
	// Found is whether a worktree that is not prunable stands at ParentPath, and IsPrime whether it is the main one.
	Found   bool
	IsPrime bool
	// HeadRead is set once the facts below are read.
	HeadRead         bool
	DetachedOrUnborn bool
	// Branch is the branch checked out at ParentPath.
	Branch string
	// PairNames are the code branch names the parent's pair may stand on.
	PairNames []string
	// HasRecordsBranch is whether Branch has a records branch, read only for a branch that is no pair name.
	HasRecordsBranch bool
}

// RefuseAddParent refuses a parent that is no linked worktree or is the prime.
// Once the HEAD facts are read, it also refuses a detached or unborn HEAD,
// and a branch that is neither a pair name nor one with a records branch, as a pair made under another prefix has.
// It returns nil for a parent that can be forked from as far as the facts go.
func RefuseAddParent(facts AddParentFacts) *Refusal {
	if !facts.Found {
		return &Refusal{
			Reason:     fmt.Sprintf("--parent %q is not a pair of this hub: no linked worktree at %s", facts.Parent, facts.ParentPath),
			WayForward: "way forward: run `lym fabric pairs` to list the hub's pairs and name one of them",
		}
	}
	if facts.IsPrime {
		return &Refusal{
			Reason:     fmt.Sprintf("--parent %q names the prime", facts.Parent),
			WayForward: "way forward: drop --parent and run the add from the prime, since without --parent the add forks from the acting worktree's HEAD",
		}
	}
	if !facts.HeadRead {
		return nil
	}
	if facts.DetachedOrUnborn {
		return &Refusal{
			Reason:     fmt.Sprintf("--parent %q is on a detached HEAD or an unborn branch and has no branch to fork from", facts.Parent),
			WayForward: fmt.Sprintf("way forward: run `lym fabric checkout %s` in %s, then re-run the add", facts.PairNames[0], facts.ParentPath),
		}
	}
	if !slices.Contains(facts.PairNames, facts.Branch) && !facts.HasRecordsBranch {
		return &Refusal{
			Reason:     fmt.Sprintf("--parent %q has %q checked out, not its own pair branch %q", facts.Parent, facts.Branch, facts.PairNames[0]),
			WayForward: fmt.Sprintf("way forward: run `lym fabric checkout %s` in %s, then re-run the add", facts.PairNames[0], facts.ParentPath),
		}
	}
	return nil
}

// AdoptCheckedOut is a branch an add would adopt that a worktree already holds.
type AdoptCheckedOut struct {
	Branch string
	Path   string
	// Records is true when Branch is the records branch and Path a records worktree.
	Records bool
}

// FindAdoptCheckedOut returns the first worktree that is not prunable and holds codeBranch among codeEntries.
// Failing that, it returns the first that holds recordsBranch among recordsEntries.
// It returns nil when neither list has one.
func FindAdoptCheckedOut(codeEntries, recordsEntries []fabriclayout.WorktreeEntry, codeBranch, recordsBranch string) *AdoptCheckedOut {
	for _, entry := range codeEntries {
		if !entry.Prunable && entry.Branch == codeBranch {
			return &AdoptCheckedOut{Branch: codeBranch, Path: filepath.FromSlash(entry.Path)}
		}
	}
	for _, entry := range recordsEntries {
		if !entry.Prunable && entry.Branch == recordsBranch {
			return &AdoptCheckedOut{Branch: recordsBranch, Path: filepath.FromSlash(entry.Path), Records: true}
		}
	}
	return nil
}

// NewPairAnchor returns the anchor a new pair moves to, or "" when requested asks for no move:
// when it is empty or names the fork point's own anchor, forkAnchor.
func NewPairAnchor(requested, forkAnchor string) string {
	if requested == "" || filepath.Clean(requested) == filepath.Clean(forkAnchor) {
		return ""
	}
	return requested
}
