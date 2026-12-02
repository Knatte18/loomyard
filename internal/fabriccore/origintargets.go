// origintargets.go holds the rule that chooses the local branches a reconcile judges against origin.

package fabriccore

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// OriginTarget is one local branch a reconcile judges, with where it lives.
type OriginTarget struct {
	// Repo is the repository side: code, records or bolt.
	Repo   string
	Branch string
	// RepoDir is the repository the branch's network calls run in.
	RepoDir  string
	Worktree string
	// CodeWorktree is the code worktree of the branch's pair, empty for Bolt.
	CodeWorktree string
	// Slug is the pair's slug, empty for the prime and for Bolt.
	Slug  string
	Prime bool
	// Detached reports that the pair's code worktree is detached under a detach marker.
	// The code target then names the marker's branch.
	Detached bool
	// Tracking is the commit the branch's origin tracking ref holds, and TrackingFound whether that ref exists.
	Tracking      string
	TrackingFound bool
}

// OriginTargetFacts is what the choice of a reconcile's judged branches reads.
type OriginTargetFacts struct {
	Scope fabriclayout.ReconcileScope
	// OwnWorktree is where the run scope's code worktree sits, empty for a hub scope.
	OwnWorktree string
	// ParentRead reports that the run's origin record was read.
	// ParentBranch is its parent branch, empty when no record names one.
	ParentRead   bool
	ParentBranch string
	// CodeEntries and RecordsEntries are the worktree lists of the code and records repositories.
	CodeEntries    []fabriclayout.WorktreeEntry
	RecordsEntries []fabriclayout.WorktreeEntry
	// DetachedBranches maps the listed path of each detached code worktree to the branch its detach marker names.
	// The branch is empty when no marker stands.
	DetachedBranches map[string]string
	// UnreadMarkers holds the listed path of each detached code worktree whose detach marker could not be read.
	UnreadMarkers map[string]bool
	// RecordsSiblings maps the listed path of each code worktree to where its records sibling sits.
	RecordsSiblings map[string]string
	RecordsDir      string
	BoltDir         string
}

// OriginTargetChoice is the answer of the choice of a reconcile's judged branches.
// Its targets still lack their tracking refs, which TrackedOriginTargets reads them by.
type OriginTargetChoice struct {
	Refusal *Refusal
	// ReadParent asks for the run's origin record before the targets are chosen.
	ReadParent bool
	Targets    []OriginTarget
	// Pairs are the slugs of the pairs the scope covers.
	Pairs []string
	// CodeDir is the code repository's main worktree.
	CodeDir string
	// Absent reports that the run scope's own pair is not there.
	Absent bool
}

// ChooseOriginTargets chooses the branches a reconcile judges: every pair's code and records branch, and Bolt's.
// A run scope keeps only its own pair and the pair standing on its recorded parent branch.
// It asks for that record first.
// A detached code worktree is listed under the branch its detach marker names.
// When no marker names one, it is left out with its records branch.
// A detached worktree whose marker cannot be read is left out the same way, so it fails no reconcile.
// A run scope whose code worktree is not registered is refused, unless the scope may find its pair absent.
// With that allowance an unregistered or prunable pair is absent:
// its slug joins the pairs and no branch but Bolt's is listed.
func ChooseOriginTargets(f OriginTargetFacts) OriginTargetChoice {
	var choice OriginTargetChoice
	wanted := func(path, branch string) bool { return true }
	if f.Scope.Run != "" {
		own := slices.IndexFunc(f.CodeEntries, func(entry fabriclayout.WorktreeEntry) bool { return SamePath(entry.Path, f.OwnWorktree) })
		registered := own >= 0
		switch {
		case !registered && !f.Scope.PairMayBeAbsent:
			return OriginTargetChoice{Refusal: &Refusal{
				Reason:     fmt.Sprintf("origin reconcile of run %s: no pair worktree %s", f.Scope.Run, f.OwnWorktree),
				WayForward: "check that the slug names a pair of this hub; a run whose pair is gone takes no run-scoped reconcile",
			}}
		case !registered || (f.CodeEntries[own].Prunable && f.Scope.PairMayBeAbsent):
			choice.Absent = true
			choice.Pairs = append(choice.Pairs, f.Scope.Run)
			wanted = func(string, string) bool { return false }
		case !f.ParentRead:
			return OriginTargetChoice{ReadParent: true}
		default:
			wanted = func(path, branch string) bool {
				return SamePath(path, f.OwnWorktree) || (f.ParentBranch != "" && branch == f.ParentBranch)
			}
		}
	}

	for _, entry := range f.CodeEntries {
		if entry.Main {
			choice.CodeDir = filepath.FromSlash(entry.Path)
		}
		if entry.Prunable || entry.Branch == "" || f.UnreadMarkers[entry.Path] {
			continue
		}
		branch, detached := f.DetachedBranches[entry.Path]
		if !detached {
			branch = entry.Branch
		}
		if branch == "" || !wanted(entry.Path, branch) {
			continue
		}
		worktree := filepath.FromSlash(entry.Path)
		slug := ""
		if !entry.Main {
			slug = filepath.Base(filepath.Clean(worktree))
			choice.Pairs = append(choice.Pairs, slug)
		}
		code := OriginTarget{Repo: fabriclayout.RepoCode, Branch: branch, Worktree: worktree, CodeWorktree: worktree, Slug: slug, Prime: entry.Main, Detached: detached}
		choice.Targets = append(choice.Targets, code)
		if sibling, found := recordsBranchAt(f.RecordsEntries, f.RecordsSiblings[entry.Path]); found {
			records := code
			records.Repo, records.Branch, records.Worktree = fabriclayout.RepoRecords, sibling, f.RecordsSiblings[entry.Path]
			choice.Targets = append(choice.Targets, records)
		}
	}
	if branch, found := recordsBranchAt(f.RecordsEntries, f.BoltDir); found {
		choice.Targets = append(choice.Targets, OriginTarget{Repo: fabriclayout.RepoBolt, Branch: branch, Worktree: f.BoltDir})
	}

	for i := range choice.Targets {
		choice.Targets[i].RepoDir = f.RecordsDir
		if choice.Targets[i].Repo == fabriclayout.RepoCode {
			choice.Targets[i].RepoDir = choice.CodeDir
		}
	}
	return choice
}

// recordsBranchAt returns the branch the records worktree at path stands on, and whether one stands there on a branch.
func recordsBranchAt(entries []fabriclayout.WorktreeEntry, path string) (string, bool) {
	if path == "" {
		return "", false
	}
	i := slices.IndexFunc(entries, func(entry fabriclayout.WorktreeEntry) bool { return SamePath(entry.Path, path) })
	if i < 0 || entries[i].Branch == "" {
		return "", false
	}
	return entries[i].Branch, true
}

// TrackedOriginTargets returns the targets that have an origin tracking ref, in order.
// A branch never pushed has no origin head to judge against.
func TrackedOriginTargets(targets []OriginTarget) []OriginTarget {
	var kept []OriginTarget
	for _, target := range targets {
		if target.TrackingFound {
			kept = append(kept, target)
		}
	}
	return kept
}

// SamePath reports whether a worktree path as git lists it and a path built by fabric name the same directory.
func SamePath(listed, built string) bool {
	return filepath.Clean(filepath.FromSlash(listed)) == filepath.Clean(built)
}
