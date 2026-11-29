// prune.go implements the Prune verb, which finds and optionally removes stale or orphaned warp↔weft pairs.
// A pair is stale when its warp worktree directory is missing.
// A pair is orphaned when a weft worktree has no warp sibling.
// Prune works on directory names (`<slug>-weft`), so fabric's branch-naming scheme does not affect this file.
//
// Removal uses `git worktree remove --force`; uncommitted tracked changes protect a weft worktree unless force is set.
// This is the refuse-then-offer-force posture of Remove: uncommitted work is never discarded silently.
//
// Ownership is checked before either mode acts, and force does not bypass it.
// The orphan pass chooses hub children by directory name alone,
// so an ordinary `<hub>/notes-weft/` directory and an unrelated git clone at `<hub>/proj-weft/` both match.
// Fabric deletes a path only when the hub's weft repo registers it as a linked worktree.
// Everything else is reported Unowned and left alone, in both modes.
// The same rule governs removeWarpWorktreeDir on the warp side:
// a refusal by `git worktree remove` is not permission to delete the path.
//
// Prune also reports each hub directory named as a valid pair slug that no worktree registration covers.
// Such a directory may be a task worktree path that a late writer refilled after a removal.
// It blocks a new pair of its slug.
// Nothing shows fabric created it, so it is reported Unowned in both modes and never removed.
//
// Prune removes weft worktrees only and deletes no weft branch: orphaned branches are left to Cleanup.
// So it has no archive step; the teardown child's archive belongs to the verbs that delete a branch.
//
// The verdict is the same in both modes, so a dry run's Protected and Unowned flags match what --apply would do.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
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

	run, err := t.readPrune(rec, l, worktrees, apply, force)
	if err != nil {
		return PruneResult{}, err
	}
	snapshot, err := run.sweep(run.runners())
	if err != nil {
		return PruneResult{}, err
	}
	return PruneResult{Entries: fabriccore.PruneEntries(snapshot.Prune)}, nil
}

// pruneRun holds the snapshot of one prune and runs its removals.
type pruneRun struct {
	rec      *Mutations
	location *lymcwd.Location
	facts    fabriccore.PruneFacts
}

// readPrune reads the listed worktrees, the hub's directories and what is known of each candidate.
func (t *Topology) readPrune(rec *Mutations, l *lymcwd.Location, entries []fabriclayout.WorktreeEntry, apply, force bool) (*pruneRun, error) {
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
		return nil, fmt.Errorf("read hub directory: %w", err)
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
		applyStalePairProtection(force, &candidate)
		facts.Candidates[slug] = candidate
	}
	return &pruneRun{rec: rec, location: l, facts: facts}, nil
}

// sweep runs the prune's rule with runners and returns the snapshot it ended on.
func (r *pruneRun) sweep(runners map[fabriccore.ActionKind]actionRunner) (fabriccore.Snapshot, error) {
	read := func(_ fabriccore.Phase, _ []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
		snapshot.Prune = r.facts
		return nil
	}
	return runRule(fabriccore.Prune, fabriccore.Prune(fabriccore.Snapshot{}), read, nil, runners, nil)
}

// runners returns the runner of a removal.
// A failed removal is kept on its candidate and is no failure of the action, so it never stops the sweep.
func (r *pruneRun) runners() map[fabriccore.ActionKind]actionRunner {
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionWorktreeRemove: func(action fabriccore.Action) error {
			for slug, candidate := range r.facts.Candidates {
				if candidate.RecordsPath == action.Path {
					candidate.Removed = removeStalePair(r.rec, r.location, slug, &candidate)
					r.facts.Candidates[slug] = candidate
				}
			}
			return nil
		},
	}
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
func applyStalePairProtection(force bool, candidate *fabriccore.PruneCandidate) {
	if force {
		return
	}
	if _, statErr := os.Stat(candidate.RecordsPath); statErr != nil {
		return
	}
	dirty, _, err := worktreeDirty(scopeTracked, candidate.RecordsPath)
	candidate.Dirty = err == nil && dirty
}

// removeStalePair removes the candidate's records worktree when it exists.
// It prunes administrative state in both repos.
// Errors are recorded in candidate.RemoveError.
// It returns true only when a weft worktree existed and was removed without error.
//
// It is reached only for a candidate that is neither unowned nor protected.
// So the path is either absent or a registered linked worktree of the hub's weft repo.
// The directory-removal fallback below relies on that.
// It runs only after git declines to remove a path that git still registers as a worktree.
// That is recoverable bookkeeping, not data loss.
// The same rule and justification apply to removeWarpWorktreeDir's fallback.
// rec is the calling verb's own recorder, threaded through every gate call this helper makes.
func removeStalePair(rec *Mutations, l *lymcwd.Location, slug string, candidate *fabriccore.PruneCandidate) bool {
	weftPath := candidate.RecordsPath
	weftRepoRoot, weftRepoRootErr := RecordsRepoRoot(l)
	if weftRepoRootErr != nil {
		candidate.RemoveError = fmt.Sprintf("resolve weft repo root: %v", weftRepoRootErr)
		return false
	}

	removed := false

	if _, statErr := os.Stat(weftPath); statErr == nil {
		req := pathRequest{
			what:      "remove weft worktree",
			container: l.HubPath,
			target:    weftPath,
			ownership: ownedRegisteredLinkedWorktree(weftRepoRoot),
			dirtiness: dirtyScopeTracked(),
			force:     true,
		}
		err := removeGitWorktree(rec, req, weftRepoRoot)
		if err != nil {
			var gitErr *gitexec.GitError
			if !errors.As(err, &gitErr) {
				// git never ran, or the gate refused before it could: destroy nothing.
				candidate.RemoveError = fmt.Sprintf("git worktree remove: %v", err)
				return false
			}

			if !isRegisteredLinkedWorktreeIn(weftRepoRoot, weftPath) {
				// The registration vanished between the ownership read and here (a concurrent
				// prune, an external `git worktree prune`). Report git's own reason and delete
				// nothing: an unregistered path is never fabric's to remove.
				candidate.RemoveError = fmt.Sprintf(
					"git refused to remove weft worktree %q (git exit %d): %s; it is no longer a linked worktree of %s, so fabric will not delete the directory itself",
					weftPath, gitErr.ExitCode, strings.TrimSpace(gitErr.Stderr), weftRepoRoot)
				return false
			}
			// force: true mirrors the primary request above.
			// A candidate that is tracked-dirty and reaches here is one the operator asked to discard.
			// Refusing it would demand --force from an operator who already passed it, and leave the pair half torn down.
			fallbackReq := pathRequest{
				what:      "remove weft worktree",
				container: l.HubPath,
				target:    weftPath,
				ownership: ownedRegisteredLinkedWorktree(weftRepoRoot),
				dirtiness: dirtyScopeTracked(),
				force:     true,
			}
			if removeErr := removePath(rec, fallbackReq); removeErr != nil {
				// The %d is this worktree-remove call's exit code; the %v is the removePath fallback's own failure.
				candidate.RemoveError = fmt.Sprintf("remove weft worktree %q failed (git exit %d); fallback cleanup also failed: %v", weftPath, gitErr.ExitCode, removeErr)
				return false
			}
		}
		removed = true
	}

	// The warp repo's `.git/worktrees/<slug>` registration can outlive the warp worktree directory it describes.
	// That is the situation a stale pair starts from, and the `git worktree prune` below clears the registration.
	// Mutations are recorded only after their effect is observed.
	// So probe the admin path just before the best-effort prunes.
	// Append KindWorktreeRemoved at the pair's warp worktree path only if the probe found it and it is then gone.
	warpAdminPath := filepath.Join(l.WorktreePath(), ".git", "worktrees", slug)
	_, warpAdminStatErr := os.Lstat(warpAdminPath)
	warpAdminWasRegistered := warpAdminStatErr == nil

	// Best-effort: a failed prune leaves a stale registration the next reconcile or prune
	// re-reports, and it must not turn a completed removal into an error.
	_, _ = gitexec.Run([]string{"worktree", "prune"}, weftRepoRoot)
	// Best-effort, same reasoning as the weft-side prune above.
	_, _ = gitexec.Run([]string{"worktree", "prune"}, l.WorktreePath())

	if warpAdminWasRegistered {
		if _, statErr := os.Lstat(warpAdminPath); os.IsNotExist(statErr) {
			rec.Append(fabriclayout.KindWorktreeRemoved, filepath.Join(l.HubPath, slug), "git worktree prune")
		}
	}

	return removed
}
