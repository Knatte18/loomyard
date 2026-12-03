// cleanup.go implements the Cleanup verb.
// It finds weft branches with no warp worktree sibling and reports, or archives and deletes, them.
// The rules in fabriccore decide which branches are protected and in what order an orphan's steps run.
//
// Liveness is judged in branch space, not against worktree directory names:
// the primary pair's worktree directory is the repo name, and its branch is the default branch.
// Cleanup walks only suffixed weft branches, so the unsuffixed default branch is never a candidate.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// removeBeforeWeftDeleteHook is nil in production.
// It runs before each leased delete of a weft branch on origin.
var removeBeforeWeftDeleteHook func()

// CleanupResult reports the outcome of one cleanup sweep.
// It lists every orphaned weft branch: deleted, protected, or only reported.
// It embeds MutationRecord, which carries the mutations accumulated over the call.
type CleanupResult struct {
	fabriclayout.MutationRecord
	// Entries lists the orphaned weft branches and their dispositions.
	Entries []fabriclayout.CleanupBranchEntry `json:"entries"`
	// RemoteSkippedReason gives the reason no remote deletion was attempted at all.
	// It is set only when the weft repo has no origin remote configured.
	// It is kept out of RemoteError, which decides the exit code, so a missing origin exits 0.
	// The skip is reported once for the verb, not once per branch.
	RemoteSkippedReason string `json:"remote_skipped_reason,omitempty"`
	// ArchiveSkippedReason gives the once-per-verb reason no archive tag was pushed.
	// It is set when no origin is configured; the branches are still deleted, and it never fails the verb.
	ArchiveSkippedReason string `json:"archive_skipped_reason,omitempty"`
}

// Cleanup finds weft branches with no warp worktree sibling and reports or deletes them.
// Apply gates whether any deletion happens, and a branch checked out at a worktree is always protected.
// The repo's primary weft branch is protected in every mode, because branch-space liveness alone cannot protect it.
// force is reserved; no gate in this verb consults it.
// remote gates whether an orphan weft branch deleted locally is also deleted on the weft repo's origin.
// A remote deletion failure never makes Cleanup return a non-nil error;
// it is recorded on the entry and the sweep continues.
// The remote deletion is leased on the origin tip the archive read,
// so a branch that origin moved since stays on origin and is reported in the entry's RemoteKeptReason.
// An orphan that origin does not hold gets no remote deletion.
// Under apply, an orphan is archived and deleted only when its slug's teardown lock is taken by one try,
// and its pair is not found live under that lock.
// The archive runs whatever remote says;
// an archive failure fills the entry's Error and keeps the branch, local and remote, without aborting the sweep.
// An orphan whose slug's teardown lock is held is skipped whole, with Skipped and SkippedReason set;
// any other lock error fills Error and keeps the branch.
// An orphan that a worktree turned live since the enumeration gets no entry.
// The sweep pushes no weft branch,
// and an orphan whose origin tip the local tip does not contain gets a second archive tag at that tip;
// that tag is recorded in the entry's OriginArchiveTag.
func (t *Topology) Cleanup(l *lymcwd.Location, apply, force, remote bool) (res CleanupResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	run, err := t.readCleanup(rec, newSnapshotReader(l.HubPath, nil), l, apply, remote)
	if err != nil {
		return CleanupResult{}, err
	}
	for _, i := range run.candidates() {
		if err := t.cleanupOrphan(run, i); err != nil {
			return CleanupResult{}, err
		}
	}
	return run.result(), nil
}

// cleanupRun reads the snapshot of one sweep and runs the actions of each orphan.
type cleanupRun struct {
	topology *Topology
	rec      *Mutations
	location *lymcwd.Location
	facts    fabriccore.CleanupFacts
}

// readCleanup reads, through reader, what the sweep classes the records branches on.
func (t *Topology) readCleanup(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, apply, remote bool) (*cleanupRun, error) {
	primary, err := primaryWeftBranch(reader, l)
	if err != nil {
		return nil, err
	}
	facts := fabriccore.CleanupFacts{
		Apply: apply, Remote: remote, OriginRemote: originRemoteName, Worktree: l.WorktreePath(),
		PrimaryBranch: primary, BranchPrefix: t.cfg.BranchPrefix,
	}

	// The pre-check runs under a dry run too, so the operator hears up front that a remote apply would do nothing on origin.
	if remote {
		if root, rootErr := RecordsRepoRoot(l); rootErr != nil {
			facts.RecordsRootError = rootErr.Error()
		} else if _, urlErr := reader.repo(root).RemoteURL(originRemoteName); urlErr != nil {
			facts.OriginURLError = urlErr.Error()
		}
	}

	if facts.LiveWarpBranches, err = liveWarpBranchSet(l); err != nil {
		return nil, err
	}
	branches, err := listWeftBranches(reader, l)
	if err != nil {
		return nil, fmt.Errorf("list weft branches: %w", err)
	}
	for i := range branches {
		if warpBranch, ok := fabriclayout.WeftWarpSlug(branches[i].Name); ok {
			branches[i].Orphan.Slug = slugOfBranch(t.cfg, warpBranch)
		}
	}
	facts.Branches = branches
	return &cleanupRun{topology: t, rec: rec, location: l, facts: facts}, nil
}

// candidates returns the indexes of the orphans the sweep is to delete, none on a dry run.
func (r *cleanupRun) candidates() []int {
	if !r.facts.Apply {
		return nil
	}
	var indexes []int
	for _, entry := range fabriccore.CleanupEntries(r.facts) {
		if !entry.Protected {
			indexes = append(indexes, slices.IndexFunc(r.facts.Branches, func(b fabriccore.CleanupBranchFacts) bool { return b.Name == entry.Branch }))
		}
	}
	return indexes
}

// result returns what the sweep reports.
func (r *cleanupRun) result() CleanupResult {
	result := CleanupResult{Entries: fabriccore.CleanupEntries(r.facts)}
	result.RemoteSkippedReason, result.ArchiveSkippedReason = fabriccore.CleanupSkippedReasons(r.facts)
	return result
}

// sweep runs the rule of the orphan at index i under hold, its teardown lock, nil when the lock was not taken.
// The lock is released once the orphan's remote job is handed over, or when the rule ends without one.
// The outcomes of the orphan's steps are kept on its facts.
func (r *cleanupRun) sweep(i int, hold teardownHold) error {
	r.facts.Current = i
	reader := newSnapshotReader(r.location.HubPath, nil)
	reader.field(fabriccore.FieldCleanup, func(*fabriccore.Snapshot) error {
		r.readUnderLock(reader)
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Cleanup = r.facts })
	env := newRunEnv(r.topology, r.location, r.rec, reader)
	env.hold = hold
	defer func() {
		if env.hold != nil {
			env.hold.finish(nil)
		}
	}()
	snapshot, err := runRule(fabriccore.CleanupOrphan, fabriccore.CleanupOrphan(fabriccore.Snapshot{}), reader, nil, env, nil)
	r.facts.Branches[i].Orphan.Outcomes = snapshot.Outcomes
	return err
}

// readUnderLock reads the current orphan through reader while its teardown lock is held;
// a failed read is a fact of the orphan.
// The live branches are read again, since the sweep listed them before an Add of the slug may have finished.
func (r *cleanupRun) readUnderLock(reader *snapshotReader) {
	branch := &r.facts.Branches[r.facts.Current]
	orphan := &branch.Orphan
	if orphan.LockBusyReason != "" || orphan.LockError != "" {
		return
	}
	live, err := liveWarpBranchSet(r.location)
	if err != nil {
		orphan.LiveReadError = err.Error()
		return
	}
	if warpBranch, _ := fabriclayout.WeftWarpSlug(branch.Name); live[warpBranch] {
		orphan.Live = true
		return
	}

	root, err := RecordsRepoRoot(r.location)
	if err != nil {
		orphan.ArchiveError = fmt.Errorf("%w: archive weft tip of %q: resolve weft repo: %w", ErrArchiveFailed, branch.Name, err).Error()
		return
	}
	if _, urlErr := reader.repo(root).RemoteURL(originRemoteName); urlErr != nil {
		orphan.NoOrigin, orphan.OriginError = true, urlErr.Error()
		return
	}
	if orphan.Tip, err = reader.branchTip(root, branch.Name); err != nil {
		orphan.ArchiveError = fmt.Errorf("%w: %w", ErrArchiveFailed, err).Error()
	}
}

// cleanupSweepRerun is the re-run the sweeps name when a slug's teardown lock is held:
// no verb is named, since more than one command reaches the sweeps.
const cleanupSweepRerun = "re-run the cleanup once it finishes"

// teardownLockHeldReason is why a sweep keeps a slug whose teardown lock a push or a removal holds.
func teardownLockHeldReason(slug string) string {
	return fmt.Sprintf("kept: the teardown lock of the pair %q is held by a push or a removal; %s", slug, cleanupSweepRerun)
}

// liveWarpBranchSet lists the branches some warp worktree has checked out, from the git-registered worktrees only.
// A worktree whose branch cannot be read, a stale registration, is skipped.
func liveWarpBranchSet(l *lymcwd.Location) (map[string]bool, error) {
	entries, err := List(l.WorktreePath())
	if err != nil {
		return nil, fmt.Errorf("list warp worktrees: %w", err)
	}
	live := make(map[string]bool, len(entries))
	for _, entry := range entries {
		branch, branchErr := readBranch(filepath.Clean(filepath.FromSlash(entry.Path)))
		if branchErr != nil {
			continue
		}
		live[branch] = true
	}
	return live, nil
}

// cleanupOrphan sweeps the orphan at index i under the teardown lock of its slug, which it takes with one try.
// What happened is kept on the orphan's facts; the error returned is a fault of the executor alone.
func (t *Topology) cleanupOrphan(run *cleanupRun, i int) error {
	orphan := &run.facts.Branches[i].Orphan
	if t.cleanupAfterEnumerate != nil {
		t.cleanupAfterEnumerate()
	}
	// The lock file is the sweep's scratch state, not a mutation of the pair, so it joins no record:
	// a sweep whose archive fails before any deletion stays unmutated.
	hold, lockErr := t.holdTeardown(NewMutations(run.location.HubPath), run.rec, run.location, orphan.Slug, true, cleanupSweepRerun, true)
	switch {
	case errors.Is(lockErr, ErrPairBusy):
		orphan.LockBusyReason = teardownLockHeldReason(orphan.Slug)
	case lockErr != nil:
		orphan.LockError = lockErr.Error()
	}
	return run.sweep(i, hold)
}

// primaryWeftBranch returns the weft branch paired with the repo's primary warp branch.
// It is the one weft line the orphan sweep must never enumerate.
// A hub whose primary cannot be read is refused.
// The records store is read through reader.
func primaryWeftBranch(reader *snapshotReader, l *lymcwd.Location) (string, error) {
	branch, refusal := fabriccore.PrimaryWeftBranch(readPrimaryWeftFacts(reader, l))
	if refusal != nil {
		return "", refusal
	}
	return branch, nil
}

// readPrimaryWeftFacts reads, through reader, what names the primary weft branch, stopping at the first read that fails.
func readPrimaryWeftFacts(reader *snapshotReader, l *lymcwd.Location) (facts fabriccore.PrimaryWeftFacts) {
	recordsDir, err := RecordsRepoRoot(l)
	if err != nil {
		facts.RootError = err.Error()
		return facts
	}
	facts.RecordsDir = recordsDir
	namespace, err := originNamespaceAt(reader.repo(recordsDir), recordsDir)
	if err != nil {
		facts.StoreError = err.Error()
		return facts
	}
	if namespace != (gitrepo.RefNamespace{}) {
		facts.OneRepository = true
		records := reader.repo(recordsDir)
		recorded, _, err := records.Config(fabriclayout.PrimeRecordsBranchKey)
		if err != nil {
			facts.StoreError = err.Error()
			return facts
		}
		facts.PrimeRecordsBranch = strings.TrimSpace(recorded)
		if facts.PrimeRecordsBranch == "" {
			return facts
		}
		if facts.BranchExists, err = records.BranchExists(facts.PrimeRecordsBranch); err != nil {
			facts.StoreError = err.Error()
		}
		return facts
	}

	facts.BoardDir = fabriclayout.BoltDir(l.HubPath)
	boardBranch, err := readBranch(facts.BoardDir)
	if err != nil {
		facts.BoardError = err.Error()
		return facts
	}
	facts.BoardBranch = strings.TrimSpace(boardBranch)
	return facts
}

// listWeftBranches returns every branch in the weft repo with its checked-out worktree path if any.
// The weft repo is read through reader.
func listWeftBranches(reader *snapshotReader, l *lymcwd.Location) ([]fabriccore.CleanupBranchFacts, error) {
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return nil, fmt.Errorf("resolve weft repo root: %w", err)
	}
	checkouts, err := reader.repo(weftRepoRoot).BranchCheckouts()
	if err != nil {
		return nil, fmt.Errorf("list weft branches failed: %w", err)
	}

	var branches []fabriccore.CleanupBranchFacts
	for _, checkout := range checkouts {
		branches = append(branches, fabriccore.CleanupBranchFacts{Name: checkout.Name, WorktreePath: checkout.WorktreePath})
	}
	return branches, nil
}
