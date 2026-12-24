// cleanup.go implements the Cleanup verb.
// It finds weft branches with no warp worktree sibling and reports, or archives and deletes, them.
// Liveness is judged in branch space, since the primary pair's worktree directory is the repo name, not its branch.

package fabricengine

import (
	"encoding/json"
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
type CleanupResult struct {
	fabriclayout.MutationRecord
	// Entries lists the orphaned weft branches and their dispositions.
	Entries []fabriclayout.CleanupBranchEntry `json:"entries"`
	// RemoteSkippedReason gives the once-per-verb reason no remote deletion was attempted.
	// It is kept out of RemoteError, so a missing origin never fails the verb.
	RemoteSkippedReason string `json:"remote_skipped_reason,omitempty"`
	// ArchiveSkippedReason gives the once-per-verb reason no archive tag was pushed; it never fails the verb.
	ArchiveSkippedReason string `json:"archive_skipped_reason,omitempty"`
	// OriginOnlySkippedReason gives the once-per-verb reason no branch that only origin holds was listed.
	// It never fails the verb, since every such branch is kept.
	OriginOnlySkippedReason string `json:"origin_only_skipped_reason,omitempty"`
}

// Cleanup finds weft branches with no warp worktree sibling and reports or deletes them.
// Apply gates whether any deletion happens.
// force is reserved and has no effect.
// remote gates whether an orphan deleted locally is also deleted on the weft repo's origin.
// It also lists each weft branch that only origin holds.
// It leaves out the branch of a run another machine owns, and one whose need it cannot tell:
// a slug the local board lacks, or a name that ends in such a run's slug or a standing run's.
// Any other branch whose run stands at its entry on origin's board is listed as skipped.
// So is a branch whose slug has a local set-aside tag on a commit carrying the review mark, since its author owns it.
// Under apply any other such branch is archived and deleted on origin, and one origin moved since the listing is kept.
// A failed remote deletion is only recorded on the entry.
// A branch origin moved since its archive stays there and is reported in the entry's RemoteKeptReason.
// Under apply, an orphan is archived and deleted only when two conditions hold:
// its slug's teardown lock is free, without waiting for it, and its pair is not live while the lock is held.
// A branch whose archive failed is kept, with the entry's Error set.
// A held lock skips the orphan with Skipped and SkippedReason set.
// An orphan a worktree turned live since the enumeration gets no entry.
// Neither does a branch on origin alone that a run came to need since, or a review pair came to keep.
// The sweep pushes no weft branch.
// An orphan whose origin tip the local tip does not contain gets a second archive tag at that tip.
// That tag is recorded in OriginArchiveTag.
// An orphan whose origin record carries the review mark is kept under a local set-aside tag, with no step on origin.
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

// cleanupRun holds the snapshot of one sweep.
type cleanupRun struct {
	topology *Topology
	rec      *Mutations
	location *lymcwd.Location
	facts    fabriccore.CleanupFacts
}

// readCleanup returns one sweep of the weft branches of l's repository, as apply and remote ask for it.
func (t *Topology) readCleanup(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, apply, remote bool) (*cleanupRun, error) {
	primary, err := primaryWeftBranch(reader, l)
	if err != nil {
		return nil, err
	}
	facts := fabriccore.CleanupFacts{
		Apply: apply, Remote: remote, OriginRemote: originRemoteName, Worktree: l.WorktreePath(),
		PrimaryBranch: primary, BranchPrefix: t.cfg.BranchPrefix,
	}

	// Runs under a dry run too, so the operator hears up front that a remote apply would do nothing on origin.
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
	if remote && facts.RecordsRootError == "" && facts.OriginURLError == "" {
		if err := t.readOriginOnly(reader, l, &facts); err != nil {
			facts.OriginOnlyError = err.Error()
		}
	}
	return &cleanupRun{topology: t, rec: rec, location: l, facts: facts}, nil
}

// candidates returns the indexes in the facts' branches of the orphans to sweep, none without apply.
func (r *cleanupRun) candidates() []int {
	if !r.facts.Apply {
		return nil
	}
	var indexes []int
	for _, entry := range fabriccore.CleanupEntries(r.facts) {
		if !entry.Protected && !entry.Skipped {
			indexes = append(indexes, slices.IndexFunc(r.facts.Branches, func(b fabriccore.CleanupBranchFacts) bool { return b.Name == entry.Branch }))
		}
	}
	return indexes
}

// result returns the sweep's report: its entries and the reasons it skipped a step.
func (r *cleanupRun) result() CleanupResult {
	result := CleanupResult{Entries: fabriccore.CleanupEntries(r.facts)}
	result.RemoteSkippedReason, result.ArchiveSkippedReason = fabriccore.CleanupSkippedReasons(r.facts)
	result.OriginOnlySkippedReason = fabriccore.OriginOnlySkippedReason(r.facts)
	return result
}

// sweep runs the rule of the orphan at index i under hold, its teardown lock, nil when the lock was not taken.
// The lock is released once the orphan's remote job is handed over, or when the rule ends without one.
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

// readUnderLock reads the current orphan while its teardown lock is held; a failed read is a fact of the orphan.
// The live branches are read again, since an Add of the slug may have finished after the sweep listed them.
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
		return
	}
	if branch.OriginTip != "" {
		// A local branch made since the listing belongs to a pair being added, so the branch is no longer origin's alone.
		if orphan.Tip != "" {
			orphan.Live = true
			return
		}
		// Another machine may have claimed the run since the listing without having moved the branch.
		// A review pair's records branch may have been swept since the listing, and its author owns the branch on origin.
		live, err := r.topology.runNeedsNow(reader.repo(root), root, r.location, *branch)
		if err == nil && !live {
			live, err = setAsideTagReviewed(r.location, reader.repo(root), root, orphan.Slug)
		}
		if err != nil {
			orphan.ArchiveError = fmt.Errorf("%w: re-read the runs and review pairs of %q: %w", ErrArchiveFailed, branch.Name, err).Error()
			return
		}
		orphan.Live = live
		return
	}
	review, err := recordsBranchIsReview(r.location, branch.Name)
	if err != nil {
		orphan.ArchiveError = fmt.Errorf("%w: read the origin record of %q: %w", ErrArchiveFailed, branch.Name, err).Error()
		return
	}
	if review && orphan.Tip != "" {
		orphan.SetAsideTag = fabriccore.SetAsideTagName(setAsideTagPrefix, orphan.Slug, orphan.Tip)
	}
}

// recordsBranchIsReview reports whether the origin record the records branch holds carries the review mark.
// A branch with no record reads false.
func recordsBranchIsReview(l *lymcwd.Location, branch string) (bool, error) {
	content, found, err := RecordsBranchFile(l, branch, fabriclayout.OriginRecordRel())
	if err != nil || !found {
		return false, err
	}
	var origin fabriclayout.Origin
	if err := json.Unmarshal(content, &origin); err != nil {
		return false, err
	}
	return origin.Review, nil
}

// cleanupSweepRerun is the re-run advice for a held teardown lock; no verb is named, since several reach the sweeps.
const cleanupSweepRerun = "re-run the cleanup once it finishes"

// teardownLockHeldReason returns the reason an orphan is kept while the teardown lock of the pair slug is held.
func teardownLockHeldReason(slug string) string {
	return fmt.Sprintf("kept: the teardown lock of the pair %q is held by a push or a removal; %s", slug, cleanupSweepRerun)
}

// liveWarpBranchSet lists the branches some warp worktree has checked out, from the git-registered worktrees only.
// A stale registration, whose branch cannot be read, is skipped.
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

// cleanupOrphan sweeps the orphan at index i under the teardown lock of its slug, taken on one try.
// The error returned is a fault of the executor alone; what happened is kept on the orphan's facts.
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

// primaryWeftBranch returns the weft branch paired with the repo's primary warp branch, which the sweep never enumerates.
func primaryWeftBranch(reader *snapshotReader, l *lymcwd.Location) (string, error) {
	branch, refusal := fabriccore.PrimaryWeftBranch(readPrimaryWeftFacts(reader, l))
	if refusal != nil {
		return "", refusal
	}
	return branch, nil
}

// readPrimaryWeftFacts returns what the primary weft branch is decided from; a failed read is one of the facts.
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
