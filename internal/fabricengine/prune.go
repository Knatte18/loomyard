// prune.go implements the Prune verb, which finds and optionally removes stale or orphaned warp↔weft pairs.
// A pair is stale when its warp worktree directory is missing.
// A pair is orphaned when a weft worktree has no warp sibling.
// Prune works on directory names (`<slug>-weft`), so fabric's branch-naming scheme does not affect this file.
//
// The orphan pass chooses hub children by directory name alone,
// so fabric deletes a path only when the hub's weft repo registers it as a linked worktree, and force does not lift that.
// The same rule governs removeWarpWorktreeDir on the warp side:
// a refusal by `git worktree remove` is not permission to delete the path.
//
// Prune removes weft worktrees only and deletes no weft branch: orphaned branches are left to Cleanup.
// So it has no archive step; the teardown child's archive belongs to the verbs that delete a branch.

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
// It lists every stale or orphaned pair, whether or not it was removed.
// The embedded MutationRecord holds the mutations recorded over the call.
type PruneResult struct {
	fabriclayout.MutationRecord
	// Entries lists the pairs that were identified, with Removed set on those actually deleted.
	// It is never nil, so the CLI envelope renders `"entries":[]` rather than `"entries":null` when nothing was stale.
	Entries []fabriclayout.PruneEntry `json:"entries"`
}

// Prune identifies stale or orphaned warp↔weft pairs.
// When apply is true, it removes their stale weft worktrees.
// A weft worktree with uncommitted tracked changes is protected unless force is true.
// The forced removal would otherwise discard those changes without a trace.
// Per-entry removal errors and protection reasons are recorded in PruneEntry.Error.
// A hub directory named as a pair slug that is not a registered worktree is reported Unowned and never removed.
// Its PruneEntry.Error says how to clear it.
func (t *Topology) Prune(l *lymcwd.Location, apply, force bool) (res PruneResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	worktrees, err := List(l.WorktreePath())
	if err != nil {
		return PruneResult{}, fmt.Errorf("list worktrees: %w", err)
	}
	// A dry run changes nothing, so only an applying Prune rewrites the hub workspace file.
	// It is rewritten even when the read of the hub directory below fails.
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

// readPrune reads the listed worktrees, the hub's directories and what is known of each candidate.
// Each candidate's records worktree is read through reader.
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

// applyStalePairOwnership reads whether something is at the candidate's records worktree path.
// It also reads whether the hub's weft repo registers that path as a linked worktree.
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
//
// The probe checks tracked files only.
// `git worktree remove --force` discards tracked modifications silently.
// Untracked files are the ordinary residue of an abandoned pair.
// Refusing on them would protect nothing and make prune useless on the debris it exists to clear.
// A probe that cannot run reads not dirty.
// Git cannot read such a worktree, so it has no tracked work to lose.
// The records worktree is read through reader.
func applyStalePairProtection(reader *snapshotReader, force bool, candidate *fabriccore.PruneCandidate) {
	if force {
		return
	}
	if _, statErr := os.Stat(candidate.RecordsPath); statErr != nil {
		return
	}
	dirty, _, err := worktreeDirty(scopeTracked, reader.repo(candidate.RecordsPath), candidate.RecordsPath)
	candidate.Dirty = err == nil && dirty
}
