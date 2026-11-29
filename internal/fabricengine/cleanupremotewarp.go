// cleanupremotewarp.go implements the sweep of leftover task branches on the warp repo's origin.
// It imports no GitHub client: the caller passes in the set of open pull request heads.

package fabricengine

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// CleanupRemoteWarp classifies the warp origin's branches and, with apply, deletes the leftover task branches.
// A branch is fabric-managed when the weft origin holds one of two things:
// an archive/<slug>/* tag, or a RecordsBranchName(branch) branch for it.
// Here slug is the branch without the current branch prefix.
// A branch lacking the prefix is read as the bare slug of a pair made before the prefix was set,
// and the weft evidence alone decides whether it is managed.
// A managed branch is a deletion candidate unless one of these holds:
// it is origin's default branch;
// a hub worktree has it checked out;
// it heads an open pull request;
// or it carries work not landed on the default branch.
// Every other entry carries the reason it was kept.
// Without apply nothing is deleted.
// With apply, each candidate goes through the destructive gate, leased to the tip observed at enumeration.
// It is tried only when two things hold:
// the slug's teardown lock can be taken on one try, and no hub worktree has it checked out under that lock.
// The landed check counts a local tag as holding the tip's commits.
// Before each delete, the sweep therefore pushes the slug's archive tags that origin lacks.
// A failed tag push fills that entry's Error and keeps the branch.
// The sweep pushes no branch.
// A candidate whose tip's work only another local branch then holds is therefore kept with a Reason.
// A refusal or a lost lease fills that entry's Error, and the sweep continues.
// A candidate whose lock is held, or that a worktree has checked out under the lock, is kept with a Reason.
// Any other lock error fills its Error.
// A nil openPRHeads means the caller could not establish the open pull request set:
// every deletion is then refused and only entries are returned.
// Callers that can establish it pass a non-nil map, empty when no pull request is open.
// There is no force parameter: nothing overrides a kept branch.
func (t *Topology) CleanupRemoteWarp(l *lymcwd.Location, apply bool, openPRHeads map[string]bool) (fabriclayout.RemoteWarpCleanupResult, error) {
	return t.cleanupRemoteWarp(l, apply, openPRHeads, nil)
}

// cleanupRemoteWarp classifies the warp origin's branches and, with apply, deletes the leftover ones.
// afterEnumerate, when not nil, runs once the tips are observed and before any deletion;
// a test uses it to move a tip in between.
func (t *Topology) cleanupRemoteWarp(l *lymcwd.Location, apply bool, openPRHeads map[string]bool, afterEnumerate func()) (res fabriclayout.RemoteWarpCleanupResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()
	res.Entries = []fabriclayout.RemoteWarpBranchEntry{}

	run, err := t.readRemoteWarp(rec, l, apply, openPRHeads)
	if err != nil {
		return res, err
	}
	if res.SkippedReason = fabriccore.RemoteWarpSkippedReason(run.facts); res.SkippedReason != "" {
		return res, nil
	}

	if afterEnumerate != nil {
		afterEnumerate()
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

// remoteWarpRun reads the snapshot of one sweep of origin's task branches and runs the actions of each candidate.
type remoteWarpRun struct {
	topology *Topology
	rec      *Mutations
	location *lymcwd.Location
	facts    fabriccore.RemoteWarpFacts
}

// readRemoteWarp reads what the sweep keeps or offers each of origin's branches on.
// A code store with no origin reads nothing else.
func (t *Topology) readRemoteWarp(rec *Mutations, l *lymcwd.Location, apply bool, openPRHeads map[string]bool) (*remoteWarpRun, error) {
	run := &remoteWarpRun{topology: t, rec: rec, location: l, facts: fabriccore.RemoteWarpFacts{
		Apply: apply, OriginRemote: originRemoteName, OpenPRHeads: openPRHeads, OpenPRsKnown: openPRHeads != nil,
		Slugs: map[string]string{}, PairBranches: map[string][]string{},
		Unlanded: map[string]string{}, Candidates: map[string]fabriccore.RemoteWarpCandidate{},
	}}
	facts := &run.facts
	repoDir := l.WorktreePath()
	if _, urlErr := gitrepo.New(repoDir).RemoteURL(originRemoteName); urlErr != nil {
		facts.OriginError = urlErr.Error()
		return run, nil
	}

	var err error
	if facts.Tips, err = remoteBranchTips(repoDir); err != nil {
		return nil, err
	}
	if facts.DefaultBranch, err = remoteDefaultBranch(repoDir); err != nil {
		return nil, err
	}
	weftRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return nil, fmt.Errorf("resolve weft repo root: %w", err)
	}
	if facts.RecordsBranches, err = remoteBranchTips(weftRoot); err != nil {
		return nil, err
	}
	if facts.ArchiveTagRefs, err = remoteTagRefs(weftRoot, fabriclayout.ArchiveTagPrefix+"*"); err != nil {
		return nil, err
	}
	if facts.CheckedOut, err = checkedOutBranches(repoDir); err != nil {
		return nil, err
	}
	// One fetch makes every observed tip's objects local and brings the default branch's tracking ref up to date;
	// the landed check compares against that ref.
	if _, err := gitrepo.New(repoDir).FetchWithArgs("--no-tags", originRemoteName); err != nil {
		return nil, fmt.Errorf("fetch %q: %w", originRemoteName, err)
	}
	for branch := range facts.Tips {
		slug := slugOfBranch(t.cfg, branch)
		facts.Slugs[branch], facts.PairBranches[branch] = slug, pairBranchNames(t.cfg, slug)
	}
	// With no landed verdict read yet, the candidates are the branches no other condition keeps.
	for _, branch := range run.candidates() {
		facts.Unlanded[branch] = unlandedReason(repoDir, branch, facts.Tips[branch], run.parent(), false)
	}
	return run, nil
}

// parent returns the tracking ref the landed check compares against.
func (r *remoteWarpRun) parent() string {
	return originRemoteName + "/" + r.facts.DefaultBranch
}

// candidates returns the branches no condition read so far keeps, sorted.
func (r *remoteWarpRun) candidates() []string {
	var branches []string
	for _, entry := range fabriccore.RemoteWarpEntries(r.facts) {
		if entry.Candidate {
			branches = append(branches, entry.Branch)
		}
	}
	return branches
}

// sweep runs the rule of the candidate branch with runners and returns the snapshot it ended on.
func (r *remoteWarpRun) sweep(branch string, runners map[fabriccore.ActionKind]actionRunner) (fabriccore.Snapshot, error) {
	r.facts.Current = branch
	return runRule(fabriccore.RemoteWarpDelete, fabriccore.RemoteWarpDelete(fabriccore.Snapshot{}), r.read, nil, runners, nil)
}

// read fills the snapshot of the current candidate; a failed read is a fact of the candidate.
// The first read is of the checkouts, since the sweep's earlier read may predate an Add of the slug.
// The read the rule asks for after the owed tag pushes is of the landed verdict with local branches left out.
// A reread that names no field runs no check.
func (r *remoteWarpRun) read(_ fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	branch := r.facts.Current
	candidate := r.facts.Candidates[branch]
	repoDir := r.location.WorktreePath()
	switch {
	case candidate.LockBusyReason != "" || candidate.LockError != "":
	case len(snapshot.Outcomes) == 0:
		checkedOut, err := checkedOutBranches(repoDir)
		if err != nil {
			candidate.CheckoutError = err.Error()
		}
		candidate.CheckedOut = checkedOut[branch]
	case len(fields) > 0 && len(snapshot.Outcomes) == 1 && snapshot.Outcomes[0].Class == fabriccore.OutcomeDone:
		candidate.LandedRead = true
		candidate.Unlanded = unlandedReason(repoDir, branch, r.facts.Tips[branch], r.parent(), true)
	}
	r.facts.Candidates[branch] = candidate
	snapshot.RemoteWarp = r.facts
	return nil
}

// runners returns the runners of the current candidate's actions; what each did is kept on the candidate's facts.
func (r *remoteWarpRun) runners() map[fabriccore.ActionKind]actionRunner {
	repoDir := r.location.WorktreePath()
	keep := func(change func(*fabriccore.RemoteWarpCandidate)) {
		candidate := r.facts.Candidates[r.facts.Current]
		change(&candidate)
		r.facts.Candidates[r.facts.Current] = candidate
	}
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionSeamCall: func(fabriccore.Action) error {
			// A discard job with no tip of its own names the code store alone, and leaves no tag out.
			job := fabriccore.TeardownJob{Kind: fabriccore.TeardownKindDiscard, Slug: r.facts.Slugs[r.facts.Current]}
			err := pushOwedTagsByRule(r.rec, r.location, job, r.topology.archiveSleep)
			if err != nil {
				keep(func(c *fabriccore.RemoteWarpCandidate) { c.PushError = err.Error() })
			}
			return err
		},
		fabriccore.ActionRefDelete: func(action fabriccore.Action) error {
			deleted, err := deleteRemoteBranch(r.rec, remoteBranchRequest{
				what:      "delete leftover task branch on remote",
				repoDir:   repoDir,
				remote:    originRemoteName,
				branch:    action.Ref,
				ownership: ownedPairWarpBranch(action.Ref, r.facts.DefaultBranch),
				dirtiness: dirtyUnlandedRemoteTip(r.parent()),
				leaseSHA:  action.Expect,
				force:     false,
			})
			keep(func(c *fabriccore.RemoteWarpCandidate) {
				c.Deleted = deleted
				if refusal, ok := RefusalOf(err); ok {
					c.RefusalReason = refusal.Reason
				} else if err != nil {
					c.DeleteError = err.Error()
				}
			})
			return err
		},
	}
}

// checkedOutBranches lists the branches some worktree of the repository at repoDir has checked out.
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

// deleteLeftoverUnderLock sweeps the candidate branch under the teardown lock of its slug, which it takes on one try.
// What happened is kept on the candidate's facts; the error returned is a fault of the executor alone.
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
	_, err := run.sweep(branch, run.runners())
	return err
}

// unlandedReason runs the landed check of tip against parent and returns why it failed.
// It returns the empty string when the tip's work is landed on parent.
// With localBranchesDoNotHold, a commit that only a local branch also holds counts as held nowhere else.
func unlandedReason(repoDir, branch, tip, parent string, localBranchesDoNotHold bool) string {
	err := checkUnlandedRemoteTip(remoteBranchRequest{
		what:                   "check leftover task branch on remote",
		repoDir:                repoDir,
		remote:                 originRemoteName,
		branch:                 branch,
		dirtiness:              dirtyUnlandedRemoteTip(parent),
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

// remoteBranchTips maps every branch of dir's records namespace on originRemoteName to its tip SHA.
// A branch outside the namespace, such as a code branch in a one-repository hub, is not listed.
func remoteBranchTips(dir string) (map[string]string, error) {
	ns, err := originNamespaceAt(dir)
	if err != nil {
		return nil, err
	}
	out, err := gitexec.Run([]string{"ls-remote", originRemoteName, ns.Branch("*")}, dir)
	if err != nil {
		return nil, fmt.Errorf("list branches on %q: %w", originRemoteName, err)
	}
	tips := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		sha, ref, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		if local, mapped := ns.LocalRef(ref); mapped && strings.HasPrefix(local, "refs/heads/") {
			tips[strings.TrimPrefix(local, "refs/heads/")] = sha
		}
	}
	return tips, nil
}

// remoteTagRefs lists the local refs/tags/ names of the tags on originRemoteName that match pattern.
// pattern is relative to the tags prefix, so the same pattern serves a code store and a one-repository records store.
func remoteTagRefs(dir, pattern string) ([]string, error) {
	ns, err := originNamespaceAt(dir)
	if err != nil {
		return nil, err
	}
	out, err := gitexec.Run([]string{"ls-remote", originRemoteName, ns.Tag(pattern)}, dir)
	if err != nil {
		return nil, fmt.Errorf("list tags on %q: %w", originRemoteName, err)
	}
	var refs []string
	for _, line := range strings.Split(out, "\n") {
		_, ref, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		name, _ := strings.CutSuffix(ref, "^{}")
		if local, mapped := ns.LocalRef(name); mapped && strings.HasPrefix(local, "refs/tags/") {
			refs = append(refs, local+strings.TrimPrefix(ref, name))
		}
	}
	return refs, nil
}

// PlainArchiveTagsOnOrigin lists the archive and owner archive tags under origin's plain refs/tags/.
// It reads a one-repository hub.
// Each tag carries the commands that move it under the code store's archive prefix and delete the plain ref.
// The commands run from the code worktree at l, and the prefix sits below the records namespace root.
// The push of both is atomic, so a failed move deletes nothing.
// A two-repository hub, and a code store with no origin remote, list none.
// A code store whose origin URL cannot be read for any other reason is an error.
// The list is sorted by ref, and empty rather than nil.
func PlainArchiveTagsOnOrigin(l *lymcwd.Location) ([]fabriclayout.PlainArchiveTag, error) {
	tags := []fabriclayout.PlainArchiveTag{}
	recordsRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return tags, fmt.Errorf("resolve weft repo root: %w", err)
	}
	ns, err := originNamespaceAt(recordsRoot)
	if err != nil || ns == (gitrepo.RefNamespace{}) {
		return tags, err
	}
	codeDir := l.WorktreePath()
	if _, urlErr := gitrepo.New(codeDir).RemoteURL(originRemoteName); urlErr != nil {
		if errors.Is(urlErr, gitrepo.ErrRemoteNotConfigured) {
			return tags, nil
		}
		return tags, fmt.Errorf("read the origin URL of the code store at %s: %w", codeDir, urlErr)
	}

	prefixes := []string{"refs/tags/" + fabriclayout.ArchiveTagPrefix, "refs/tags/" + fabriclayout.OwnerArchiveTagPrefix}
	out, err := gitexec.Run([]string{"ls-remote", originRemoteName, prefixes[0] + "*", prefixes[1] + "*"}, codeDir)
	if err != nil {
		return tags, fmt.Errorf("list the archive tags under %q's plain refs/tags/: %w", originRemoteName, err)
	}
	codeTags := fabriclayout.RecordsNamespaceRoot + fabriclayout.RecordsNamespaceCodeTags
	for _, line := range strings.Split(out, "\n") {
		sha, ref, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || strings.HasSuffix(ref, "^{}") || !slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(ref, p) }) {
			continue
		}
		name := strings.TrimPrefix(ref, "refs/tags/")
		tags = append(tags, fabriclayout.PlainArchiveTag{Ref: ref, SHA: sha, WayForward: fmt.Sprintf(
			"move it under %s with `git -C %s fetch --no-tags %s %s`, then `git -C %s push --atomic %s %s:%s%s :%s`",
			codeTags, codeDir, originRemoteName, ref, codeDir, originRemoteName, sha, codeTags, name, ref)})
	}
	sort.Slice(tags, func(i, j int) bool { return tags[i].Ref < tags[j].Ref })
	return tags, nil
}

// remoteDefaultBranch returns the branch that the HEAD of originRemoteName points at.
func remoteDefaultBranch(dir string) (string, error) {
	out, err := gitexec.Run([]string{"ls-remote", "--symref", originRemoteName, "HEAD"}, dir)
	if err != nil {
		return "", fmt.Errorf("read the default branch of %q: %w", originRemoteName, err)
	}
	for _, line := range strings.Split(out, "\n") {
		target, ok := strings.CutPrefix(strings.TrimSpace(line), "ref: refs/heads/")
		if !ok {
			continue
		}
		if name, _, found := strings.Cut(target, "\t"); found && name != "" {
			return name, nil
		}
	}
	return "", fmt.Errorf("cannot determine the default branch of %q", originRemoteName)
}
