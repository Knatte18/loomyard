// landingchain.go holds the git steps of landing several branches at once:
// the chain of landing commits, the guarded move onto it, and the newest-landing read.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ChainLink is one branch to land on a chain.
type ChainLink struct {
	// Slug names the run that lands.
	Slug string
	// TaskHead is the commit whose work the link lands.
	TaskHead string
	// Message is the whole landing commit message, its landing trailer included.
	Message string
	// TrueMerge keeps TaskHead as a second parent of the landing commit; otherwise the landing squashes.
	TrueMerge bool
	// MergeTask marks a link whose work is the merge itself, so only the history holds it.
	MergeTask bool
}

// ChainCommit is the landing commit of one run on a chain.
type ChainCommit struct {
	Slug   string
	Commit string
}

// ChainResult is a built landing chain and the links it left out, each list in link order.
type ChainResult struct {
	Commits []ChainCommit
	// Conflicted are the slugs whose work does not merge cleanly onto the chain.
	Conflicted []string
	// Held are the slugs whose work the chain already holds.
	Held []string
}

// BuildLandingChain writes one landing commit per link, each on the one before it and the first on base.
// A link whose work the chain already holds, or which does not merge cleanly, adds no commit.
// The chain holds a MergeTask link once its task head is an ancestor, and any other once merging it changes no file.
// It writes commit objects alone, moving no ref and touching neither worktree nor index.
// base and every task head are resolved before the first commit is written.
func (f *Fabric) BuildLandingChain(base string, links []ChainLink) (ChainResult, error) {
	previous, err := f.code.ResolveSHA(base)
	if err != nil {
		return ChainResult{}, fmt.Errorf("fabricengine: landing chain: resolve base %s: %w", base, err)
	}
	heads := make([]string, len(links))
	for i, link := range links {
		if heads[i], err = f.code.ResolveSHA(link.TaskHead); err != nil {
			return ChainResult{}, fmt.Errorf("fabricengine: landing chain: resolve the task head of %s: %w", link.Slug, err)
		}
	}

	var result ChainResult
	for i, link := range links {
		fail := func(err error) (ChainResult, error) {
			return ChainResult{}, fmt.Errorf("fabricengine: landing chain: land %s: %w", link.Slug, err)
		}
		var held bool
		if link.MergeTask {
			held, err = f.IsAncestor(heads[i], previous)
		} else {
			held, err = f.HoldsWork(previous, heads[i])
		}
		if err != nil {
			return fail(err)
		}
		if held {
			result.Held = append(result.Held, link.Slug)
			continue
		}
		// The merged tree has to stay in the repository's store, where the commit over it needs it.
		merged, err := f.code.MergeTreeStages(previous, heads[i])
		if err != nil {
			return fail(err)
		}
		if !merged.Clean {
			result.Conflicted = append(result.Conflicted, link.Slug)
			continue
		}
		parents := []string{previous}
		if link.TrueMerge {
			parents = append(parents, heads[i])
		}
		commit, err := f.code.WriteCommitTree(merged.Tree, parents, link.Message)
		if err != nil {
			return fail(err)
		}
		result.Commits = append(result.Commits, ChainCommit{Slug: link.Slug, Commit: commit})
		previous = commit
	}
	return result, nil
}

// MergesClean reports whether merging source into base stops on no conflict, without changing anything.
func (f *Fabric) MergesClean(base, source string) (bool, error) {
	baseSHA, err := f.code.ResolveSHA(base)
	if err != nil {
		return false, fmt.Errorf("fabricengine: clean-merge test: %w", err)
	}
	sourceSHA, err := f.code.ResolveSHA(source)
	if err != nil {
		return false, fmt.Errorf("fabricengine: clean-merge test: %w", err)
	}
	_, clean, err := f.code.MergeTree(baseSHA, sourceSHA)
	if err != nil {
		return false, fmt.Errorf("fabricengine: clean-merge test: %w", err)
	}
	return clean, nil
}

// MoveCodeTo fast-forwards the checked-out code branch and its worktree from base to tip, and reports whether it did.
// A branch whose head is not base is left as it is, and the records side is never moved.
// A detached HEAD, or tracked uncommitted changes, are refused with a *MergeGuardError.
// A tip that does not descend from base is an error.
func (f *Fabric) MoveCodeTo(base, tip string) (bool, error) {
	fail := func(err error) (bool, error) {
		return false, fmt.Errorf("fabricengine: move the code branch from %s to %s: %w", base, tip, err)
	}
	baseSHA, err := f.code.ResolveSHA(base)
	if err != nil {
		return fail(err)
	}
	tipSHA, err := f.code.ResolveSHA(tip)
	if err != nil {
		return fail(err)
	}

	reasons, err := detachedHeadReason(f)
	if err != nil {
		return fail(err)
	}
	var dirtyReasons, dirtyPaths []string
	kind, err := fabriccore.DecideCodeMove(fabriccore.CodeMoveProbes{
		Detached: len(reasons) > 0,
		HeadAtBase: func() (bool, error) {
			head, err := f.code.CurrentSHA()
			return head == baseSHA, err
		},
		Dirty: func() (bool, error) {
			var err error
			dirtyReasons, dirtyPaths, err = pairDirtyReason(f)
			return len(dirtyReasons) > 0, err
		},
		TipDescendsFromBase: func() (bool, error) { return f.code.IsAncestor(baseSHA, tipSHA) },
	})
	if err != nil {
		return fail(err)
	}
	switch kind {
	case fabriccore.CodeMoveRefused:
		return false, newMergeGuardError(append(reasons, dirtyReasons...)).withDirt(f.warpPath, dirtyPaths)
	case fabriccore.CodeMoveNotDescending:
		return false, fmt.Errorf("fabricengine: move the code branch: %s does not descend from %s", tip, base)
	case fabriccore.CodeMoveStays:
		return false, nil
	}
	if err := f.code.MergeFFOnly(tipSHA); err != nil {
		return fail(err)
	}
	return true, nil
}

// NewestLandingOf returns the newest commit on branch's first-parent history whose landing trailer names slug.
// The boolean reports whether such a commit was found.
func NewestLandingOf(l *lymcwd.Location, branch, slug string) (string, bool, error) {
	commits, err := firstParentLog(newSnapshotReader(l.HubPath, nil).repo(l.WorktreePath()), "refs/heads/"+branch)
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: find the landing of %s on %s: %w", slug, branch, err)
	}
	sha, found := fabriccore.NewestLandingOf(commits, slug)
	return sha, found, nil
}
