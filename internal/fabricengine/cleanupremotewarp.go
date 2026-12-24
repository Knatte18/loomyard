// cleanupremotewarp.go implements the sweep of leftover task branches on the warp repo's origin.
// It also lists the archive tags under origin's plain refs/tags/.

package fabricengine

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// MergedPRLookup returns the number of the merged pull request from branch whose head commit is tip, 0 when none is.
type MergedPRLookup func(branch, tip string) (int, error)

// CleanupRemoteWarp classifies the warp origin's branches and, with apply, deletes the leftover task branches.
// The result tells which branches are fabric-managed and which are kept, each kept entry carrying its reason.
// With apply, a candidate is deleted only while origin still has it at the tip the call first read.
// A candidate is left alone when its slug's teardown lock is busy, which is not waited for,
// or when a worktree has it checked out once the lock is held.
// A branch whose tip is the head commit of a merged pull request counts as landed.
// mergedPR is asked only about a tip that otherwise fails the landed check.
// A failed lookup keeps the branch and is named in its reason, and a nil mergedPR finds none.
// The landed check counts a local tag as holding the tip's commits.
// Before each delete the sweep therefore pushes the slug's archive tags that origin lacks; it pushes no branch.
// A refusal, a lost lease or a failed tag push fills that entry's Error and the sweep continues.
// A nil openPRHeads means the caller could not establish the open pull request set:
// every deletion is then refused and only entries are returned.
// There is no force parameter: nothing overrides a kept branch.
func (t *Topology) CleanupRemoteWarp(l *lymcwd.Location, apply bool, openPRHeads map[string]bool, mergedPR MergedPRLookup) (res fabriclayout.RemoteWarpCleanupResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()
	res.Entries = []fabriclayout.RemoteWarpBranchEntry{}

	run, err := t.readRemoteWarp(newSnapshotReader(l.HubPath, nil), rec, l, apply, openPRHeads, mergedPR)
	if err != nil {
		return res, err
	}
	if res.SkippedReason = fabriccore.RemoteWarpSkippedReason(run.facts); res.SkippedReason != "" {
		return res, nil
	}

	if apply && openPRHeads != nil {
		for _, branch := range run.candidates() {
			if err := t.deleteLeftoverUnderLock(run, branch); err != nil {
				return res, err
			}
		}
	}
	res.Entries = fabriccore.RemoteWarpEntries(run.facts)
	return res, nil
}

// remoteWarpRun holds the snapshot of one sweep of origin's task branches.
type remoteWarpRun struct {
	topology *Topology
	rec      *Mutations
	location *lymcwd.Location
	mergedPR MergedPRLookup
	facts    fabriccore.RemoteWarpFacts
}

// readRemoteWarp reads what the sweep keeps or offers each of origin's branches on.
// A code store with no origin reads nothing else.
func (t *Topology) readRemoteWarp(reader *snapshotReader, rec *Mutations, l *lymcwd.Location, apply bool, openPRHeads map[string]bool, mergedPR MergedPRLookup) (*remoteWarpRun, error) {
	run := &remoteWarpRun{topology: t, rec: rec, location: l, mergedPR: mergedPR, facts: fabriccore.RemoteWarpFacts{
		Apply: apply, OriginRemote: originRemoteName, OpenPRHeads: openPRHeads, OpenPRsKnown: openPRHeads != nil,
		Slugs: map[string]string{}, PairBranches: map[string][]string{},
		Unlanded: map[string]string{}, MergedPRs: map[string]int{}, Candidates: map[string]fabriccore.RemoteWarpCandidate{},
	}}
	facts := &run.facts
	repoDir := l.WorktreePath()
	code := reader.repo(repoDir)
	if _, urlErr := code.RemoteURL(originRemoteName); urlErr != nil {
		facts.OriginError = urlErr.Error()
		return run, nil
	}

	var err error
	if facts.Tips, err = remoteBranchTips(code, repoDir); err != nil {
		return nil, err
	}
	if facts.DefaultBranch, err = remoteDefaultBranch(code); err != nil {
		return nil, err
	}
	weftRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return nil, fmt.Errorf("resolve weft repo root: %w", err)
	}
	weft := reader.repo(weftRoot)
	if facts.RecordsBranches, err = remoteBranchTips(weft, weftRoot); err != nil {
		return nil, err
	}
	if facts.ArchiveTagRefs, err = remoteTagRefs(weft, weftRoot, fabriclayout.ArchiveTagPrefix+"*"); err != nil {
		return nil, err
	}
	if facts.CheckedOut, err = checkedOutBranches(repoDir); err != nil {
		return nil, err
	}
	// One fetch makes every observed tip's objects local and brings the default branch's tracking ref up to date;
	// the landed check compares against that ref.
	if _, err := code.FetchWithArgs("--no-tags", originRemoteName); err != nil {
		return nil, fmt.Errorf("fetch %q: %w", originRemoteName, err)
	}
	for branch := range facts.Tips {
		slug := slugOfBranch(t.cfg, branch)
		facts.Slugs[branch], facts.PairBranches[branch] = slug, pairBranchNames(t.cfg, slug)
	}
	for _, branch := range run.candidates() {
		facts.Unlanded[branch] = run.readUnlanded(code, branch, false)
	}
	return run, nil
}

// parent returns the tracking ref the landed check compares against.
func (r *remoteWarpRun) parent() string {
	return originRemoteName + "/" + r.facts.DefaultBranch
}

// candidates returns the names of the branches that are candidates for deletion.
func (r *remoteWarpRun) candidates() []string {
	var branches []string
	for _, entry := range fabriccore.RemoteWarpEntries(r.facts) {
		if entry.Candidate {
			branches = append(branches, entry.Branch)
		}
	}
	return branches
}

// sweep deletes the candidate branch unless a check keeps it, and records the outcomes in the candidate's facts.
// The caller must hold the teardown lock of the branch's slug,
// or have recorded in the candidate's facts why it does not.
func (r *remoteWarpRun) sweep(branch string) error {
	r.facts.Current = branch
	reader := newSnapshotReader(r.location.HubPath, nil)
	// Each ask reads the candidate as far as its actions have gone, so the field is a cursor.
	reader.cursorField(fabriccore.FieldRemoteWarp, func(snapshot *fabriccore.Snapshot) error {
		r.readCandidate(reader, snapshot)
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.RemoteWarp = r.facts })
	env := newRunEnv(r.topology, r.location, r.rec, reader)
	snapshot, err := runRule(fabriccore.RemoteWarpDelete, fabriccore.RemoteWarpDelete(fabriccore.Snapshot{}), reader, nil, env, nil)
	candidate := r.facts.Candidates[branch]
	candidate.Outcomes = snapshot.Outcomes
	r.facts.Candidates[branch] = candidate
	return err
}

// readCandidate reads the current candidate; a failed read is a fact of the candidate.
func (r *remoteWarpRun) readCandidate(reader *snapshotReader, snapshot *fabriccore.Snapshot) {
	branch := r.facts.Current
	candidate := r.facts.Candidates[branch]
	repoDir := r.location.WorktreePath()
	switch {
	case candidate.LockBusyReason != "" || candidate.LockError != "":
	case len(snapshot.Outcomes) == 0:
		// The checkouts are read again, since the sweep's earlier read may predate an Add of the slug.
		checkedOut, err := checkedOutBranches(repoDir)
		if err != nil {
			candidate.CheckoutError = err.Error()
		}
		candidate.CheckedOut = checkedOut[branch]
	case len(snapshot.Outcomes) == 1 && snapshot.Outcomes[0].Class == fabriccore.OutcomeDone:
		candidate.LandedRead = true
		candidate.Unlanded = r.readUnlanded(reader.repo(repoDir), branch, true)
	}
	r.facts.Candidates[branch] = candidate
}

// checkedOutBranches returns the set of branches checked out in the worktrees of the repository at repoDir.
func checkedOutBranches(repoDir string) (map[string]bool, error) {
	worktrees, err := List(repoDir)
	if err != nil {
		return nil, fmt.Errorf("list warp worktrees: %w", err)
	}
	checkedOut := make(map[string]bool, len(worktrees))
	for _, wt := range worktrees {
		checkedOut[wt.Branch] = true
	}
	return checkedOut, nil
}

// deleteLeftoverUnderLock sweeps the candidate branch under the teardown lock of its slug, taken on one try.
// The error returned is a fault of the executor alone; what happened is kept on the candidate's facts.
func (t *Topology) deleteLeftoverUnderLock(run *remoteWarpRun, branch string) error {
	slug := run.facts.Slugs[branch]
	// The lock file is the sweep's scratch state, not a mutation of the branch, so it joins no record.
	release, lockErr := t.lockPairTeardown(NewMutations(run.location.HubPath), run.location, slug, true, cleanupSweepRerun)
	var candidate fabriccore.RemoteWarpCandidate
	switch {
	case errors.Is(lockErr, ErrPairBusy):
		candidate.LockBusyReason = teardownLockHeldReason(slug)
	case lockErr != nil:
		candidate.LockError = lockErr.Error()
	default:
		defer release()
	}
	run.facts.Candidates[branch] = candidate
	return run.sweep(branch)
}

// readUnlanded returns why the landed check of origin's tip of branch failed, "" when it passed.
// A tip that failed is looked up among the merged pull requests, and a number found is kept in the facts.
// A failed lookup is added to the reason.
func (r *remoteWarpRun) readUnlanded(repo *gitrepo.Repo, branch string, localBranchesDoNotHold bool) string {
	tip := r.facts.Tips[branch]
	reason := unlandedReason(repo, r.location.WorktreePath(), branch, tip, r.parent(), localBranchesDoNotHold)
	if reason == "" || r.mergedPR == nil || r.facts.MergedPRs[branch] != 0 {
		return reason
	}
	number, err := r.mergedPR(branch, tip)
	if err != nil {
		return fmt.Sprintf("%s; the merged pull requests from the branch could not be read: %v", reason, err)
	}
	if number != 0 {
		r.facts.MergedPRs[branch] = number
	}
	return reason
}

// unlandedReason returns why the landed check of tip against parent failed, "" when the work is landed.
// With localBranchesDoNotHold, a commit that only a local branch also holds counts as held nowhere else.
func unlandedReason(repo *gitrepo.Repo, repoDir, branch, tip, parent string, localBranchesDoNotHold bool) string {
	err := checkUnlandedRemoteTip(remoteBranchRequest{
		what:                   "check leftover task branch on remote",
		repoDir:                repoDir,
		remote:                 originRemoteName,
		branch:                 branch,
		dirtiness:              dirtyUnlandedRemoteTip(repo, parent, ""),
		leaseSHA:               tip,
		localBranchesDoNotHold: localBranchesDoNotHold,
	})
	if err == nil {
		return ""
	}
	if refusal, ok := RefusalOf(err); ok {
		return refusal.Reason
	}
	return err.Error()
}

// remoteBranchTips maps every branch of dir's records namespace on origin to its tip SHA.
// A branch outside the namespace, such as a code branch in a one-repository hub, is not listed.
func remoteBranchTips(repo *gitrepo.Repo, dir string) (map[string]string, error) {
	ns, err := originNamespaceAt(repo, dir)
	if err != nil {
		return nil, err
	}
	listing, err := repo.ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{ns.Branch("*")}})
	if err != nil {
		return nil, fmt.Errorf("list branches on %q: %w", originRemoteName, err)
	}
	tips := map[string]string{}
	for _, advertised := range listing.Refs {
		if local, mapped := ns.LocalRef(advertised.Name); mapped && strings.HasPrefix(local, "refs/heads/") {
			tips[strings.TrimPrefix(local, "refs/heads/")] = advertised.SHA
		}
	}
	return tips, nil
}

// remoteTagRefs lists the local refs/tags/ names of the tags on origin that match pattern.
// pattern is relative to the tags prefix, so the same pattern serves a code store and a one-repository records store.
func remoteTagRefs(repo *gitrepo.Repo, dir, pattern string) ([]string, error) {
	ns, err := originNamespaceAt(repo, dir)
	if err != nil {
		return nil, err
	}
	listing, err := repo.ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{ns.Tag(pattern)}})
	if err != nil {
		return nil, fmt.Errorf("list tags on %q: %w", originRemoteName, err)
	}
	var refs []string
	for _, advertised := range listing.Refs {
		if local, mapped := ns.LocalRef(advertised.Name); mapped && strings.HasPrefix(local, "refs/tags/") {
			if advertised.Peeled {
				local += "^{}"
			}
			refs = append(refs, local)
		}
	}
	return refs, nil
}

// PlainArchiveTagsOnOrigin lists the archive and owner archive tags under origin's plain refs/tags/.
// Each tag carries the commands that move it under the code store's archive prefix and delete the plain ref.
// They push atomically, so a failed move deletes nothing.
// A two-repository hub, and a code store with no origin remote, list none.
// The list is sorted by ref, and empty rather than nil.
func PlainArchiveTagsOnOrigin(l *lymcwd.Location) ([]fabriclayout.PlainArchiveTag, error) {
	tags := []fabriclayout.PlainArchiveTag{}
	recordsRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return tags, fmt.Errorf("resolve weft repo root: %w", err)
	}
	reader := newSnapshotReader(l.HubPath, nil)
	ns, err := originNamespaceAt(reader.repo(recordsRoot), recordsRoot)
	if err != nil || ns == (gitrepo.RefNamespace{}) {
		return tags, err
	}
	codeDir := l.WorktreePath()
	code := reader.repo(codeDir)
	if _, urlErr := code.RemoteURL(originRemoteName); urlErr != nil {
		if errors.Is(urlErr, gitrepo.ErrRemoteNotConfigured) {
			return tags, nil
		}
		return tags, fmt.Errorf("read the origin URL of the code store at %s: %w", codeDir, urlErr)
	}

	prefixes := []string{"refs/tags/" + fabriclayout.ArchiveTagPrefix, "refs/tags/" + fabriclayout.OwnerArchiveTagPrefix}
	listing, err := code.ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{prefixes[0] + "*", prefixes[1] + "*"}})
	if err != nil {
		return tags, fmt.Errorf("list the archive tags under %q's plain refs/tags/: %w", originRemoteName, err)
	}
	codeTags := fabriclayout.RecordsNamespaceRoot + fabriclayout.RecordsNamespaceCodeTags
	for _, advertised := range listing.Refs {
		ref, sha := advertised.Name, advertised.SHA
		if advertised.Peeled || !slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(ref, p) }) {
			continue
		}
		name := strings.TrimPrefix(ref, "refs/tags/")
		tags = append(tags, fabriclayout.PlainArchiveTag{Ref: ref, SHA: sha, WayForward: fmt.Sprintf(
			"move it under %s with `git -C %s fetch --no-tags %s %s`, then `git -C %s push --atomic %s %s:%s%s :%s`%s",
			codeTags, codeDir, originRemoteName, ref, codeDir, originRemoteName, sha, codeTags, name, ref, fabriclayout.RawPushOwner)})
	}
	sort.Slice(tags, func(i, j int) bool { return tags[i].Ref < tags[j].Ref })
	return tags, nil
}

// remoteDefaultBranch returns the name of origin's default branch, without the refs/heads/ prefix.
func remoteDefaultBranch(repo *gitrepo.Repo) (string, error) {
	listing, err := repo.ListRemote(originRemoteName, gitrepo.RemoteQuery{Symrefs: true, Patterns: []string{"HEAD"}})
	if err != nil {
		return "", fmt.Errorf("read the default branch of %q: %w", originRemoteName, err)
	}
	if name, ok := strings.CutPrefix(listing.Symrefs["HEAD"], "refs/heads/"); ok && name != "" {
		return name, nil
	}
	return "", fmt.Errorf("cannot determine the default branch of %q", originRemoteName)
}
