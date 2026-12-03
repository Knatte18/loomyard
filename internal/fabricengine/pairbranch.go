// pairbranch.go reads the warp branch a pair stands on from the pair itself:
// its worktrees, then its local branches, then origin.
// This lets the branch prefix change while pairs are live.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// pairBranchNames returns the warp branch names a pair of slug may stand on under the configured prefix.
func pairBranchNames(cfg Config, slug string) []string {
	return fabriccore.PairBranchNames(cfg.BranchPrefix, slug)
}

// slugOfBranch returns the slug a warp branch names under the configured prefix.
func slugOfBranch(cfg Config, branch string) string {
	return fabriccore.SlugOfBranch(cfg.BranchPrefix, branch)
}

// PairTaskBranch returns the task branch of slug's pair.
// It reads the pair itself, not the current branch prefix alone.
// It is the task worktree's branch when that is read.
// Otherwise it is the warp branch paired with the records worktree's branch when that is read.
// Otherwise it is the first of the pair's names that a local task or records branch carries;
// when none does, it is the current prefix's name.
// A task worktree's branch is read when it is one of the pair's names or has a records branch,
// so a pair made under any earlier prefix stays recognised.
// A records worktree's branch is read when its warp branch is one of the pair's names or exists locally.
// A worktree on any other branch is not read,
// so a pair checked out onto an unrelated branch never hands that branch to a teardown.
// It reads locally and makes no network call; a worktree list or branch lookup that fails is returned.
func (t *Topology) PairTaskBranch(l *lymcwd.Location, slug string) (string, error) {
	branch, _, err := t.pairTaskBranchLocal(l, slug)
	return branch, err
}

// PairTaskBranchOrOrigin returns the task branch of slug's pair, read locally first.
// When nothing local names the pair, it returns the first of the pair's names whose task branch origin holds.
// Failing that, it returns the first whose records branch the weft origin holds.
// Failing that, it returns the one origin branch another machine's prefix names for the slug.
// The weft origin must hold that branch's records branch too.
// More than one such branch is an error.
// It returns the current prefix's name when origin holds none.
// It asks origin only when nothing local names the pair, so a pair the local read names makes no network call.
// A repository with no origin remote is not asked, and a failed lookup on a configured origin is returned.
func (t *Topology) PairTaskBranchOrOrigin(l *lymcwd.Location, slug string) (string, error) {
	snapshot, err := t.runPairBranch(l, slug, fabriccore.PairBranchOrOrigin)
	if err != nil {
		return "", err
	}
	branch, _, _ := fabriccore.PairBranchVerdict(snapshot)
	return branch, nil
}

// pairTaskBranchLocal returns the task branch of slug's pair from local worktrees and branches only.
// found is false when nothing local names the pair, and branch is then the current prefix's name.
func (t *Topology) pairTaskBranchLocal(l *lymcwd.Location, slug string) (branch string, found bool, err error) {
	snapshot, err := t.runPairBranch(l, slug, fabriccore.PairBranchLocal)
	if err != nil {
		return "", false, err
	}
	branch, found, _ = fabriccore.PairBranchVerdict(snapshot)
	return branch, found, nil
}

// runPairBranch reads the branch slug's pair stands on in the places mode names and returns the snapshot it ended on.
// It takes no lock and changes nothing.
// More than one branch under another prefix is an error naming every candidate.
func (t *Topology) runPairBranch(l *lymcwd.Location, slug string, mode fabriccore.PairBranchMode) (fabriccore.Snapshot, error) {
	facts := fabriccore.PairBranchFacts{Mode: mode, Prefix: t.cfg.BranchPrefix, Slug: slug, Read: map[fabriccore.Field]bool{}}

	start := fabriccore.PairBranchRule(fabriccore.Snapshot{PairBranch: facts})
	snapshot, err := runRule(fabriccore.PairBranchRule, start, t.pairBranchReader(l, slug, &facts), nil, nil, nil)
	if err != nil {
		return snapshot, err
	}
	if _, _, ambiguous := fabriccore.PairBranchVerdict(snapshot); len(ambiguous) > 0 {
		return snapshot, fmt.Errorf("origin holds more than one pair of slug %q under other prefixes: %s", slug, strings.Join(ambiguous, ", "))
	}
	return snapshot, nil
}

// pairBranchReader returns the reader of the pair branch fields, which copies facts into the snapshot after every read.
// A field read that succeeds is marked in facts as read, so the rule asks it once.
func (t *Topology) pairBranchReader(l *lymcwd.Location, slug string, facts *fabriccore.PairBranchFacts) *snapshotReader {
	names := pairBranchNames(t.cfg, slug)
	reader := newSnapshotReader(l.HubPath, nil)
	register := func(field fabriccore.Field, read func() error) {
		reader.field(field, func(*fabriccore.Snapshot) error {
			if err := read(); err != nil {
				return err
			}
			facts.Read[field] = true
			return nil
		})
	}

	register(fabriccore.FieldPairTaskWorktree, func() error {
		return readPairTaskWorktree(reader, l, slug, names, facts)
	})
	register(fabriccore.FieldPairRecordsWorktree, func() error {
		return readPairRecordsWorktree(reader, l, slug, facts)
	})
	register(fabriccore.FieldPairLocalBranches, func() (err error) {
		facts.LocalName, err = firstLocalPairName(reader, l, names)
		return err
	})
	register(fabriccore.FieldPairOriginTask, func() (err error) {
		facts.OriginTaskName, err = firstOnOrigin(reader, l.WorktreePath(), names, func(name string) string { return name })
		return err
	})
	register(fabriccore.FieldPairOriginRecords, func() (err error) {
		weftRoot, err := RecordsRepoRoot(l)
		if err != nil {
			return fmt.Errorf("resolve weft repo root: %w", err)
		}
		facts.OriginRecordsName, err = firstOnOrigin(reader, weftRoot, names, fabriclayout.RecordsBranchName)
		return err
	})
	register(fabriccore.FieldPairOtherPrefix, func() error {
		return readPairOtherPrefix(reader, l, slug, facts)
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.PairBranch = *facts })
	return reader
}

// readPairTaskWorktree reads, through reader, the task worktree's branch into facts.
// It asks whether a records branch exists only for a branch that is none of names.
func readPairTaskWorktree(reader *snapshotReader, l *lymcwd.Location, slug string, names []string, facts *fabriccore.PairBranchFacts) error {
	target := WorktreePath(l, slug)
	if !pathPresent(target) {
		return nil
	}
	branch, err := worktreeBranchAt(l.WorktreePath(), target)
	if err != nil {
		return err
	}
	facts.TaskWorktreeBranch = branch
	facts.TaskWorktreeHasRecords = branch != "" && !slices.Contains(names, branch) &&
		weftBranchExists(reader, l, fabriclayout.RecordsBranchName(branch))
	return nil
}

// readPairRecordsWorktree reads, through reader, the code branch paired with the records worktree's branch into facts.
// An unresolvable records repository reads as none, so a half-torn pair stays readable through its local branches.
func readPairRecordsWorktree(reader *snapshotReader, l *lymcwd.Location, slug string, facts *fabriccore.PairBranchFacts) error {
	target := RecordsWorktreePath(l, slug)
	if !pathPresent(target) {
		return nil
	}
	weftRoot, rootErr := RecordsRepoRoot(l)
	if rootErr != nil {
		return nil
	}
	branch, err := worktreeBranchAt(weftRoot, target)
	if err != nil {
		return err
	}
	warp, ok := fabriclayout.WeftWarpSlug(branch)
	if !ok {
		return nil
	}
	exists, err := localBranchExists(reader, l.WorktreePath(), warp)
	if err != nil {
		return err
	}
	facts.RecordsWorktreeCodeBranch, facts.RecordsWorktreeCodeBranchExists = warp, exists
	return nil
}

// firstLocalPairName returns, reading through reader, the first of names that a local task or records branch carries.
// It returns "" when none does.
func firstLocalPairName(reader *snapshotReader, l *lymcwd.Location, names []string) (string, error) {
	for _, name := range names {
		exists, err := localBranchExists(reader, l.WorktreePath(), name)
		if err != nil {
			return "", err
		}
		if exists || weftBranchExists(reader, l, fabriclayout.RecordsBranchName(name)) {
			return name, nil
		}
	}
	return "", nil
}

// readPairOtherPrefix reads, through reader, the code origin's branches ending in "/" and slug into facts.
// For each, it records whether the records origin holds its records branch.
// A slug holds no "/", so such a suffix leaves no ambiguity about where a prefix stops.
// A repository with no origin remote gives none, and the records origin is listed only when a code branch matches.
func readPairOtherPrefix(reader *snapshotReader, l *lymcwd.Location, slug string, facts *fabriccore.PairBranchFacts) error {
	repoDir := l.WorktreePath()
	if _, err := reader.repo(repoDir).RemoteURL(originRemoteName); err != nil {
		return nil
	}
	facts.CodeHasOrigin = true
	weftRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return fmt.Errorf("resolve weft repo root: %w", err)
	}
	if _, err := reader.repo(weftRoot).RemoteURL(originRemoteName); err != nil {
		return nil
	}
	facts.RecordsHasOrigin = true
	warpTips, err := remoteBranchTips(reader.repo(repoDir), repoDir)
	if err != nil {
		return err
	}
	var matches []string
	for branch := range warpTips {
		if strings.HasSuffix(branch, "/"+slug) {
			matches = append(matches, branch)
		}
	}
	if len(matches) == 0 {
		return nil
	}
	weftTips, err := remoteBranchTips(reader.repo(weftRoot), weftRoot)
	if err != nil {
		return err
	}
	facts.OtherPrefix = map[string]bool{}
	for _, branch := range matches {
		_, held := weftTips[fabriclayout.RecordsBranchName(branch)]
		facts.OtherPrefix[branch] = held
	}
	return nil
}

// worktreeBranchAt returns the branch checked out in the linked worktree of repoDir at target.
// It returns "" when target is no linked worktree of repoDir or sits on a detached HEAD.
func worktreeBranchAt(repoDir, target string) (string, error) {
	entries, err := List(repoDir)
	if err != nil {
		return "", err
	}
	cleanTarget := filepath.Clean(target)
	for _, entry := range entries {
		if entry.Main || entry.Prunable || filepath.Clean(filepath.FromSlash(entry.Path)) != cleanTarget {
			continue
		}
		if entry.Branch == detachedBranch {
			return "", nil
		}
		return entry.Branch, nil
	}
	return "", nil
}

// originTaskBranch returns the first of slug's pair names whose task branch origin holds.
// Failing that, it returns the one branch another machine's prefix names, whose records branch the weft origin holds.
// It returns "" when origin holds none.
// A repository with no origin remote gives "", and a failed lookup on a configured origin is returned.
func (t *Topology) originTaskBranch(l *lymcwd.Location, slug string) (string, error) {
	return t.originBranchIn(l, slug, fabriccore.PairBranchTaskOnOrigin)
}

// originPairBranch returns the first of slug's pair names whose task branch origin holds.
// Failing that, it returns the first name whose records branch the weft origin holds.
// Failing that, it returns the one branch another machine's prefix names, whose records branch the weft origin holds.
// It returns "" when none holds.
// A repository with no origin remote is not asked, and a failed lookup on a configured origin is returned.
func (t *Topology) originPairBranch(l *lymcwd.Location, slug string) (string, error) {
	return t.originBranchIn(l, slug, fabriccore.PairBranchOriginOnly)
}

// originBranchIn returns the branch a read of origin in mode finds for slug's pair, or "" when it finds none.
func (t *Topology) originBranchIn(l *lymcwd.Location, slug string, mode fabriccore.PairBranchMode) (string, error) {
	snapshot, err := t.runPairBranch(l, slug, mode)
	if err != nil {
		return "", err
	}
	branch, found, _ := fabriccore.PairBranchVerdict(snapshot)
	if !found {
		return "", nil
	}
	return branch, nil
}

// firstOnOrigin returns, reading through reader, the first of names whose branch, as branchOf maps it, exists on origin.
// The origin is that of the repository at repoDir.
// It returns "" when none exists or the repository has no origin remote.
func firstOnOrigin(reader *snapshotReader, repoDir string, names []string, branchOf func(string) string) (string, error) {
	if _, err := reader.repo(repoDir).RemoteURL(originRemoteName); err != nil {
		return "", nil
	}
	for _, name := range names {
		tip, err := remoteHeadTip(reader.repo(repoDir), repoDir, branchOf(name))
		if err != nil {
			return "", err
		}
		if tip != "" {
			return name, nil
		}
	}
	return "", nil
}
