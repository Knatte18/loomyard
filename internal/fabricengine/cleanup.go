// cleanup.go implements the Cleanup verb.
// It finds weft branches with no warp worktree sibling and deletes them according to a flag matrix.
//
// Flag matrix:
//   - apply == false: dry run; nothing is deleted.
//   - apply == true: deletes every orphan weft branch that is fabric-managed, is not the primary weft branch,
//     and is not checked out at a worktree.
//     Its slug's teardown lock is taken by one try, and the branch is deleted only when its pair is not found
//     live under that lock.
//   - remote is independent of force and requires apply to delete anything; with apply false it is a dry run.
//     When true, every orphan weft branch deleted locally is also deleted on the weft repo's origin remote,
//     leased on the origin tip its archive read.
//     A branch that origin moved since is kept and reported on the entry's RemoteKeptReason.
//     A weft repo with no origin remote reports that once per verb, on the result's RemoteSkippedReason.
//
// force is reserved; no gate in this verb consults it.
//
// A weft branch's warp sibling is recovered by WeftWarpSlug, which inverts RecordsBranchName's suffix.
// WeftWarpSlug rejects a branch without the suffix (ok is false).
// Such a branch is not fabric-managed: it is reported but never deleted, as Reconcile treats unmanaged branches.
//
// Liveness is judged in branch space, not against worktree directory names.
// A weft branch <warpBranch>-weft is a live pair when some warp worktree is checked out on <warpBranch>.
// A weft branch checked out at a worktree is always protected, whatever the liveness verdict:
// git branch -D cannot delete a checked-out branch.
// Such a branch means the pair is still on disk, for example when its warp worktree sits on a detached HEAD.
// Branch-space liveness cannot see that case.
// Directory names are not compared, because the primary pair's worktree directory is the repo name:
// its branch is the default branch.
//
// primaryWeftBranch names the primary weft branch and protects it explicitly.
// A two-repository hub's is the board's branch plus "-weft".
// A one-repository hub's is the value of the records store's lym.primeRecordsBranch.
// Branch-space liveness protects it only while the prime warp worktree sits on the default branch,
// and `lym fabric checkout` can move that worktree, which would let the sweep delete the durable weft line.
//
// The board's weft:main branch is the unsuffixed default branch, so it is never a candidate:
// Cleanup walks only suffixed weft branches.

package fabricengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// removeBeforeWeftDeleteHook is nil in production.
// It runs before each leased delete of a weft branch on origin;
// a test can use it to move origin's branch between the archive's read and that delete.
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

	run, err := t.readCleanup(rec, l, apply, remote)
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
	// hold is the current orphan's teardown lock, nil once its job was handed over or when it was not taken.
	hold teardownHold
}

// readCleanup reads what the sweep classes the records branches on.
func (t *Topology) readCleanup(rec *Mutations, l *lymcwd.Location, apply, remote bool) (*cleanupRun, error) {
	primary, err := primaryWeftBranch(l)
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
		} else if _, urlErr := gitrepo.New(root).RemoteURL(originRemoteName); urlErr != nil {
			facts.OriginURLError = urlErr.Error()
		}
	}

	if facts.LiveWarpBranches, err = liveWarpBranchSet(l); err != nil {
		return nil, err
	}
	branches, err := listWeftBranches(l)
	if err != nil {
		return nil, fmt.Errorf("list weft branches: %w", err)
	}
	for _, branch := range branches {
		listed := fabriccore.CleanupBranchFacts{Name: branch.Branch, WorktreePath: branch.WorktreePath}
		if warpBranch, ok := fabriclayout.WeftWarpSlug(branch.Branch); ok {
			listed.Orphan.Slug = slugOfBranch(t.cfg, warpBranch)
		}
		facts.Branches = append(facts.Branches, listed)
	}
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

// sweep runs the rule of the orphan at index i with runners and returns the snapshot it ended on.
func (r *cleanupRun) sweep(i int, runners map[fabriccore.ActionKind]actionRunner) (fabriccore.Snapshot, error) {
	r.facts.Current = i
	return runRule(fabriccore.CleanupOrphan, fabriccore.CleanupOrphan(fabriccore.Snapshot{}), r.read, nil, runners, nil)
}

// read fills the snapshot of the current orphan, reading under the lock before its first action.
func (r *cleanupRun) read(_ fabriccore.Phase, _ []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	if len(snapshot.Outcomes) == 0 {
		r.readUnderLock()
	}
	snapshot.Cleanup = r.facts
	return nil
}

// readUnderLock reads the current orphan while its teardown lock is held; a failed read is a fact of the orphan.
// The live branches are read again, since the sweep listed them before an Add of the slug may have finished.
func (r *cleanupRun) readUnderLock() {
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
	if _, urlErr := gitrepo.New(root).RemoteURL(originRemoteName); urlErr != nil {
		orphan.NoOrigin, orphan.OriginError = true, urlErr.Error()
		return
	}
	if orphan.Tip, err = localBranchTip(root, branch.Name); err != nil {
		orphan.ArchiveError = fmt.Errorf("%w: %w", ErrArchiveFailed, err).Error()
	}
}

// runners returns the runners of the current orphan's actions; what each did is kept on the orphan's facts.
func (r *cleanupRun) runners() map[fabriccore.ActionKind]actionRunner {
	orphan := func() *fabriccore.CleanupOrphanFacts { return &r.facts.Branches[r.facts.Current].Orphan }
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionTag: func(action fabriccore.Action) error {
			root, err := RecordsRepoRoot(r.location)
			if err == nil {
				err = createTagAt(root, action.Ref, action.SHA, "weft")
			}
			if err != nil {
				err = fmt.Errorf("%w: %w", ErrArchiveFailed, err)
				orphan().ArchiveError = err.Error()
			}
			return err
		},
		fabriccore.ActionRefDelete: func(action fabriccore.Action) error {
			err := deleteWeftBranch(r.rec, r.location, action.Ref)
			orphan().Deleted = err == nil
			if err != nil {
				orphan().DeleteError = err.Error()
			}
			return err
		},
		fabriccore.ActionSeamCall: func(fabriccore.Action) error {
			job := fabriccore.CleanupJob(fabriccore.Snapshot{Cleanup: r.facts})
			out := r.hold.finish(&job)
			r.hold = nil
			facts := orphan()
			facts.RemoteRan = out.ran
			if out.err != nil {
				facts.RemoteFailure = out.err.Error()
				return nil
			}
			facts.LocalTag, facts.OriginTag = out.archive.localTag, out.archive.originTag
			facts.RemoteDeleted, facts.RemoteError, facts.RemoteKeptReason = out.weft.RemoteDeleted, out.weft.RemoteError, out.weft.RemoteKeptReason
			return nil
		},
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
	run.hold = hold
	defer func() {
		if run.hold != nil {
			run.hold.finish(nil)
		}
	}()
	_, err := run.sweep(i, run.runners())
	return err
}

// primaryWeftBranch returns the weft branch paired with the repo's primary warp branch.
// It is the one weft line the orphan sweep must never enumerate.
// A hub whose primary cannot be read is refused.
func primaryWeftBranch(l *lymcwd.Location) (string, error) {
	branch, refusal := fabriccore.PrimaryWeftBranch(readPrimaryWeftFacts(l))
	if refusal != nil {
		return "", refusal
	}
	return branch, nil
}

// readPrimaryWeftFacts reads what names the primary weft branch, stopping at the first read that fails.
func readPrimaryWeftFacts(l *lymcwd.Location) (facts fabriccore.PrimaryWeftFacts) {
	recordsDir, err := RecordsRepoRoot(l)
	if err != nil {
		facts.RootError = err.Error()
		return facts
	}
	facts.RecordsDir = recordsDir
	namespace, err := originNamespaceAt(recordsDir)
	if err != nil {
		facts.StoreError = err.Error()
		return facts
	}
	if namespace != (gitrepo.RefNamespace{}) {
		facts.OneRepository = true
		out, err := gitexec.Run([]string{"config", "--default", "", "--get", fabriclayout.PrimeRecordsBranchKey}, recordsDir)
		if err != nil {
			facts.StoreError = err.Error()
			return facts
		}
		facts.PrimeRecordsBranch = strings.TrimSpace(out)
		if facts.PrimeRecordsBranch == "" {
			return facts
		}
		if facts.BranchExists, err = gitrepo.New(recordsDir).BranchExists(facts.PrimeRecordsBranch); err != nil {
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

// weftBranchCheckout pairs a weft branch name with its checked-out worktree path if any.
type weftBranchCheckout struct {
	Branch       string
	WorktreePath string
}

// listWeftBranches returns every branch in the weft repo with its checked-out worktree path if any.
func listWeftBranches(l *lymcwd.Location) ([]weftBranchCheckout, error) {
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return nil, fmt.Errorf("resolve weft repo root: %w", err)
	}
	out, err := gitexec.Run(
		[]string{"branch", "--format=%(refname:short)\x1f%(worktreepath)"},
		weftRepoRoot,
	)
	if err != nil {
		return nil, fmt.Errorf("list weft branches failed: %w", err)
	}

	raw := strings.TrimSpace(out)
	if raw == "" {
		return nil, nil
	}

	var branches []weftBranchCheckout
	for _, line := range strings.Split(raw, "\n") {
		name, worktreePath, _ := strings.Cut(strings.TrimSpace(line), "\x1f")
		if name == "" {
			continue
		}
		branches = append(branches, weftBranchCheckout{
			Branch:       name,
			WorktreePath: strings.TrimSpace(worktreePath),
		})
	}
	return branches, nil
}

// deleteWeftBranch deletes a weft branch through the gate's deleteBranch executor.
// force is always false here: it cannot answer the gate's primary-weft carve-out or checked-out check either way.
// rec is the mutation recorder of the calling verb.
func deleteWeftBranch(rec *Mutations, l *lymcwd.Location, branch string) error {
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return fmt.Errorf("resolve weft repo root: %w", err)
	}
	req := branchRequest{
		what:      "delete weft branch",
		repoDir:   weftRepoRoot,
		branch:    branch,
		ownership: ownedManagedBranch(l),
		dirtiness: dirtyCheckedOutBranch(),
		force:     false,
	}
	if err := deleteBranch(rec, req); err != nil {
		return fmt.Errorf("delete weft branch %q failed: %w", branch, err)
	}
	return nil
}

// deleteWeftBranchOnRemote deletes branch from the weft repo's origin remote through the gate.
// It records the outcome on entry.
// It must run only after the same branch was deleted locally.
// The gate's ownership and dirtiness answers come from local state,
// so a branch it refuses locally must keep its remote copy too.
// The deletion is leased on leaseSHA, the origin tip the caller read.
// An empty leaseSHA means origin held no copy, so nothing is deleted or reported.
// A branch that origin moved since leaseSHA is kept and reported in entry.RemoteKeptReason, never in entry.RemoteError.
// A remote failure never aborts the sweep.
// It distinguishes a gate refusal from an operational failure, so entry.RemoteError names the layer that said no.
func deleteWeftBranchOnRemote(rec *Mutations, l *lymcwd.Location, branch, weftRepoRoot, leaseSHA string, entry *fabriclayout.CleanupBranchEntry) {
	if leaseSHA == "" {
		return
	}
	req := remoteBranchRequest{
		what:      "delete weft branch on remote",
		repoDir:   weftRepoRoot,
		remote:    originRemoteName,
		branch:    branch,
		ownership: ownedManagedBranch(l),
		dirtiness: dirtyCheckedOutBranch(),
		leaseSHA:  leaseSHA,
		force:     false,
	}
	if removeBeforeWeftDeleteHook != nil {
		removeBeforeWeftDeleteHook()
	}
	deleted, err := deleteRemoteBranch(rec, req)
	if err != nil {
		if errors.Is(err, gitrepo.ErrLeaseRejected) {
			entry.RemoteKeptReason = fmt.Sprintf("kept: origin's weft branch %q moved during the removal, so it is another process's live branch", branch)
			return
		}
		if refusal, ok := RefusalOf(err); ok {
			entry.RemoteError = fmt.Sprintf("gate refused remote deletion of %q: %s", branch, refusal.Reason)
		} else {
			entry.RemoteError = fmt.Sprintf("delete remote branch %q on %q failed: %v", branch, originRemoteName, err)
		}
		return
	}
	entry.RemoteDeleted = deleted
}
