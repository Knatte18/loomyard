// prune.go implements the Prune verb, which finds and optionally removes stale or orphaned warp↔weft pairs.
// It works on directory names, not branch names, and removes weft worktrees only: orphaned branches are left to Cleanup.
// A path is deleted only when the hub's weft repo registers it as a linked worktree, and force does not lift that.
// The registration is judged before the removal, so a directory git leaves behind as it drops it is deleted too.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// PruneResult is the result of Prune.
type PruneResult struct {
	fabriclayout.MutationRecord
	// Entries lists every stale or orphaned pair, with Removed set on those actually deleted.
	// It is never nil, so the CLI envelope renders `[]` rather than `null`.
	Entries []fabriclayout.PruneEntry `json:"entries"`
}

// Prune identifies stale or orphaned warp↔weft pairs, and with apply removes their stale weft worktrees.
// A weft worktree with uncommitted tracked changes, or whose changes cannot be read, is protected unless force is true.
// Per-entry removal errors and protection reasons are recorded in PruneEntry.Error.
// A hub directory named as a pair slug that is not a registered worktree is reported Unowned and never removed.
func (t *Topology) Prune(l *lymcwd.Location, apply, force bool) (res PruneResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	worktrees, err := List(l.WorktreePath())
	if err != nil {
		return PruneResult{}, fmt.Errorf("list worktrees: %w", err)
	}
	// Rewritten even when the read of the hub directory below fails.
	if apply {
		defer regenerateAfterVerb(rec, l, "prune")
	}

	reader := newSnapshotReader(l.HubPath, nil)
	facts, err := t.readPrune(reader, l, worktrees, apply, force)
	if err != nil {
		return PruneResult{}, err
	}
	reader.field(fabriccore.FieldPrune, func(snapshot *fabriccore.Snapshot) error {
		snapshot.Prune = facts
		return nil
	})
	snapshot, err := runRule(fabriccore.Prune, fabriccore.Prune(fabriccore.Snapshot{}), reader, nil, newRunEnv(t, l, rec, reader), nil)
	if err != nil {
		return PruneResult{}, err
	}
	return PruneResult{Entries: fabriccore.PruneEntries(snapshot)}, nil
}

// readPrune returns the facts a prune of l's hub is decided on, with entries as the repository's worktrees.
// apply and force are the prune's options; with force set, the facts do not say whether a records worktree is dirty.
func (t *Topology) readPrune(reader *snapshotReader, l *lymcwd.Location, entries []fabriclayout.WorktreeEntry, apply, force bool) (fabriccore.PruneFacts, error) {
	facts := fabriccore.PruneFacts{
		Apply: apply, Force: force, HubPath: l.HubPath,
		Candidates: map[string]fabriccore.PruneCandidate{},
		PairSlugs:  map[string]string{},
	}
	for _, entry := range entries {
		path := filepath.Clean(filepath.FromSlash(entry.Path))
		_, statErr := os.Stat(path)
		facts.Worktrees = append(facts.Worktrees, fabriccore.PruneWorktree{Path: path, Missing: statErr != nil})
	}

	// A missing or unreadable hub is fatal: the orphans cannot be scanned for.
	hubEntries, err := os.ReadDir(l.HubPath)
	if err != nil {
		return facts, fmt.Errorf("read hub directory: %w", err)
	}
	for _, dirEntry := range hubEntries {
		if !dirEntry.IsDir() {
			continue
		}
		name := dirEntry.Name()
		facts.HubDirs = append(facts.HubDirs, name)
		if validateWorktreeSlug(name, t.cfg.Dirs()) == nil {
			facts.PairSlugs[name] = RecordsWorktreePath(l, name)
		}
	}

	for _, slug := range fabriccore.PruneCandidateSlugs(facts) {
		candidate := fabriccore.PruneCandidate{RecordsPath: RecordsWorktreePath(l, slug)}
		applyStalePairOwnership(l, &candidate)
		applyStalePairProtection(reader, force, &candidate)
		facts.Candidates[slug] = candidate
	}
	return facts, nil
}

// applyStalePairOwnership reads whether the candidate's records worktree exists,
// and whether the records repository registers it as a linked worktree.
// A repository root that cannot be resolved is kept as the candidate's RootError.
func applyStalePairOwnership(l *lymcwd.Location, candidate *fabriccore.PruneCandidate) {
	if _, statErr := os.Stat(candidate.RecordsPath); os.IsNotExist(statErr) {
		return
	}
	candidate.Exists = true

	root, err := RecordsRepoRoot(l)
	if err != nil {
		candidate.RootError = err.Error()
		return
	}
	candidate.RecordsRoot = root
	candidate.Registered = isRegisteredLinkedWorktreeIn(root, candidate.RecordsPath)
}

// applyStalePairProtection reads whether the candidate's records worktree is dirty, when force is unset.
// The probe checks tracked files only, since `git worktree remove --force` discards those silently.
// Untracked files are the ordinary residue of an abandoned pair that prune exists to clear.
// A probe that cannot run is kept as the candidate's DirtyErr.
func applyStalePairProtection(reader *snapshotReader, force bool, candidate *fabriccore.PruneCandidate) {
	if force {
		return
	}
	if _, statErr := os.Stat(candidate.RecordsPath); statErr != nil {
		return
	}
	dirty, _, err := worktreeDirty(scopeTracked, reader.repo(candidate.RecordsPath), candidate.RecordsPath)
	candidate.Dirty = err == nil && dirty
	if err != nil {
		candidate.DirtyErr = err.Error()
	}
}
