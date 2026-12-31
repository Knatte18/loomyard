// ownerarchive.go archives local tips of a subject another machine now owns, and reads those archives for the new owner.
// Each tip origin lacks is tagged and the tag pushed with no branch push.
// The tag of a tip that would publish a secret is not pushed, and a notice names it.

package fabricengine

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// OwnerArchivePair is one pair whose local tips an owner archive covers.
type OwnerArchivePair struct {
	// Slug names the pair's tags and its teardown lock; the prime's pair is `root`.
	Slug string
	// Pair is the pair's code worktree.
	Pair *lymcwd.Location
	// CommitUncommitted archives a worktree's uncommitted files too.
	// They are committed onto a commit made off the local tip, never onto the branch, and that commit is tagged.
	CommitUncommitted bool
}

// ArchiveOwnerTips archives each local tip of pairs that origin lacks, for the machine that now owns them.
// A pair's tips are the branches its code and records worktrees have checked out.
// Each pair is archived under its slug's teardown lock, waited on for a bounded time.
// A re-run reuses the tags an earlier run made and pushes what is missing.
// A review pair is left out, since nothing of it goes to origin.
// It returns the tags it pushed.
// In a repository with no origin remote a tip gets its local tag alone, which is not among them.
// A tip that would publish a secret gets its local tag alone, is not among them and is posted in a notice.
// Every pair is tried, and the error joins each pair's failure, each wrapping ErrArchiveFailed.
// Its calls to origin go through the network gate ctx carries, ahead of the process's installed gate.
// The end of ctx also ends a remote git call that runs under it.
func ArchiveOwnerTips(ctx context.Context, hubPath string, pairs []OwnerArchivePair) ([]string, error) {
	rec := NewMutations(hubPath)
	reader := newSnapshotReader()
	reader.network = ctx
	var tags []string
	var failures []error
	for _, pair := range pairs {
		pushed, err := archiveOwnerPair(rec, reader, hubPath, pair)
		tags = append(tags, pushed...)
		if err != nil {
			failures = append(failures, fmt.Errorf("%w: pair %s: %w", ErrArchiveFailed, pair.Slug, err))
		}
	}
	return tags, errors.Join(failures...)
}

// archiveOwnerPair archives each local tip of pair that origin lacks and returns the tags it pushed.
// A review pair is left out.
func archiveOwnerPair(rec *Mutations, reader *snapshotReader, hubPath string, pair OwnerArchivePair) ([]string, error) {
	if err := ensureTeardownLockDir(hubPath, pair.Slug); err != nil {
		return nil, err
	}
	lockPath := fabriclayout.TeardownLockPath(hubPath, pair.Slug)
	held, acquired, err := lock.AcquireWriteLockWithin(lockPath, fabriclayout.StatusPushLockWait)
	if err != nil {
		return nil, fmt.Errorf("take the teardown lock: %w", err)
	}
	if !acquired {
		return nil, fmt.Errorf("a push or removal of the pair still holds its teardown lock (%s): %w", lock.HolderNote(lockPath), ErrPairPushRunning)
	}
	defer func() { _ = held.Release() }()

	if review, err := IsReviewPair(hubPath, pair.Pair.WorktreeName); err != nil || review {
		return nil, err
	}

	var tags []string
	for _, side := range []struct{ name, dir string }{
		{"code", pair.Pair.WorktreePath()},
		{"records", RecordsWorktree(pair.Pair)},
	} {
		tag, withheld, err := archiveOwnerTip(rec, reader, side.dir, pair.Slug, side.name, pair.CommitUncommitted)
		if err != nil {
			return tags, fmt.Errorf("archive the %s tip: %w", side.name, err)
		}
		if withheld != "" {
			postWithheldTag(hubPath, pair.Slug, side.dir, withheld)
		}
		if tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags, nil
}

// postWithheldTag posts that tag, of the worktree at dir, stays on this machine over a secret.
// A failed post is logged and fails nothing.
func postWithheldTag(hubPath, slug, dir, tag string) {
	notify := installedNotifier()
	if notify == nil {
		return
	}
	line := fmt.Sprintf("the owner archive tag %s of %s stays on this machine alone, since pushing it would publish a secret", tag, dir)
	if _, err := notify(hubPath, fabriclayout.PushNotice{Line: line, Topic: "owner-archive/" + slug}); err != nil {
		logger.Warn("fabricengine: the notice of a withheld owner archive tag was not posted", "slug", slug, "tag", tag, "error", err)
	}
}

// archiveOwnerTip tags and pushes the tip of the branch checked out at dir when origin lacks it, and returns the tag.
// It returns no tag for a missing directory or a tip origin holds.
// With no origin remote it tags the tip in the local repository, and returns no tag either.
// A tip that would publish a secret is tagged and not pushed: its tag comes back as withheld, with no tag.
// With commitUncommitted set, uncommitted files are archived at a commit made off the tip; the branch and index stay put.
func archiveOwnerTip(rec *Mutations, reader *snapshotReader, dir, slug, side string, commitUncommitted bool) (tag, withheld string, err error) {
	if !pathPresent(dir) {
		return "", "", nil
	}
	repo := reader.repo(dir)
	_, originErr := repo.RemoteURL(originRemoteName)
	noOrigin := errors.Is(originErr, gitrepo.ErrRemoteNotConfigured)
	if originErr != nil && !noOrigin {
		return "", "", fmt.Errorf("read the %q remote of %s: %w", originRemoteName, dir, originErr)
	}
	branch, err := repo.CurrentBranch()
	if err != nil {
		return "", "", fmt.Errorf("read the branch checked out at %s: %w", dir, err)
	}
	tip, err := localBranchTip(repo, branch)
	if err != nil || tip == "" {
		return "", "", err
	}
	if commitUncommitted {
		if tip, err = commitUncommittedOffTip(rec, repo, dir, tip); err != nil {
			return "", "", err
		}
	}
	tag = fabriclayout.OwnerArchiveTagName(slug, tip)
	if noOrigin {
		if err := createTagAt(repo, tag, tip, side); err != nil {
			return "", "", err
		}
		logger.Info("fabricengine: owner archive tag kept on this machine, since the repository has no origin", "tag", tag, "worktree", dir)
		return "", "", nil
	}
	facts, err := ownerTipFacts(repo, dir, branch, tip)
	if err != nil {
		return "", "", err
	}
	if !fabriccore.OwnerTipToArchive(facts) {
		return "", "", nil
	}
	refused := refuseSecretFiles(reader, dir, tip)
	if refused != nil && !errors.Is(refused, ErrSecretFile) {
		return "", "", refused
	}
	if err := createTagAt(repo, tag, tip, side); err != nil {
		return "", "", err
	}
	if refused != nil {
		logger.Warn("fabricengine: owner archive tag kept on this machine over a secret", "tag", tag, "worktree", dir, "error", refused)
		return "", tag, nil
	}
	if err := pushArchiveTag(rec, reader, dir, tag); err != nil {
		return "", "", err
	}
	return tag, "", nil
}

// ownerTipFacts returns what origin holds of branch beside tip, a commit of the repository at dir.
// Origin's own tip is fetched when it is another commit.
func ownerTipFacts(repo *gitrepo.Repo, dir, branch, tip string) (fabriccore.OwnerTipFacts, error) {
	originTip, err := remoteHeadTip(repo, dir, branch)
	if err != nil {
		return fabriccore.OwnerTipFacts{}, err
	}
	facts := fabriccore.OwnerTipFacts{Tip: tip, OriginTip: originTip}
	if originTip == "" || originTip == tip {
		return facts, nil
	}
	if _, err := repo.FetchWithArgs(originRemoteName, originTip); err != nil {
		return fabriccore.OwnerTipFacts{}, fmt.Errorf("fetch the tip %s of branch %q from %q: %w", originTip, branch, originRemoteName, err)
	}
	if facts.OriginContains, err = isAncestorOrEqual(repo, tip, originTip); err != nil {
		return fabriccore.OwnerTipFacts{}, fmt.Errorf("compare the local and origin tips of branch %q: %w", branch, err)
	}
	return facts, nil
}

// commitUncommittedOffTip commits the uncommitted files of the worktree at dir, untracked ones included, off tip.
// It returns tip when nothing is uncommitted.
// No branch moves, and the worktree's own index is never touched.
func commitUncommittedOffTip(rec *Mutations, repo *gitrepo.Repo, dir, tip string) (string, error) {
	uncommitted, err := repo.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll})
	if err != nil {
		return "", fmt.Errorf("list the uncommitted paths of %s: %w", dir, err)
	}
	if len(uncommitted) == 0 {
		return tip, nil
	}
	tree, err := repo.WorktreeTree()
	if err != nil {
		return "", fmt.Errorf("write the tree of the uncommitted paths of %s: %w", dir, err)
	}
	sha, err := repo.WriteCommitTree(tree, []string{tip}, "owner archive: the uncommitted files of a run handed over")
	if err != nil {
		return "", fmt.Errorf("commit the uncommitted paths of %s: %w", dir, err)
	}
	rec.Append(fabriclayout.KindCommitCreated, dir, sha)
	return sha, nil
}

// ReadOwnerArchives reads the owner archive tags on the code and records origins of the hub of prime.
// It returns those of the slugs keep admits whose commit the slug's branch on that side's origin does not contain.
// The result is sorted by slug, side and tag.
// primeSlug names the prime's pair, whose code branch is the one the prime has checked out;
// any other slug's code branch is its pair's task branch.
// Each tag returned is fetched into its side's repository as a local tag; nothing else is written but fetched objects.
// A repository with no origin remote holds no tag to read.
func (t *Topology) ReadOwnerArchives(prime *lymcwd.Location, primeSlug string, keep func(slug string) bool) ([]fabriclayout.OwnerArchive, error) {
	recordsDir, err := RecordsRepoRoot(prime)
	if err != nil {
		return nil, fmt.Errorf("resolve the records repository: %w", err)
	}
	reader := newSnapshotReader()
	codeBranches := map[string]string{}
	codeBranchOf := func(slug string) (string, error) {
		if branch, read := codeBranches[slug]; read {
			return branch, nil
		}
		var branch string
		var err error
		if slug == primeSlug {
			branch, err = reader.repo(prime.WorktreePath()).CurrentBranch()
		} else {
			branch, err = t.PairTaskBranchOrOrigin(prime, slug)
		}
		if err != nil {
			return "", fmt.Errorf("read the code branch of %s: %w", slug, err)
		}
		codeBranches[slug] = branch
		return branch, nil
	}

	var archives []fabriclayout.OwnerArchive
	for _, side := range []struct {
		name, dir string
		branchOf  func(codeBranch string) string
	}{
		{fabriclayout.OwnerArchiveSideCode, prime.WorktreePath(), func(codeBranch string) string { return codeBranch }},
		{fabriclayout.OwnerArchiveSideRecords, recordsDir, fabriclayout.RecordsBranchName},
	} {
		branchOf := func(slug string) (string, error) {
			codeBranch, err := codeBranchOf(slug)
			if err != nil {
				return "", err
			}
			return side.branchOf(codeBranch), nil
		}
		found, err := readSideOwnerArchives(reader, side.name, side.dir, keep, branchOf)
		if err != nil {
			return nil, fmt.Errorf("read the %s owner archives: %w", side.name, err)
		}
		archives = append(archives, found...)
	}
	fabriccore.SortOwnerArchives(archives)
	return archives, nil
}

// readSideOwnerArchives returns owner archive tags on the origin of the repository at dir.
// It fetches each as a local tag.
// It returns the tags keep admits whose commit the branch branchOf names for the slug does not contain.
func readSideOwnerArchives(reader *snapshotReader, side, dir string, keep func(slug string) bool, branchOf func(slug string) (string, error)) ([]fabriclayout.OwnerArchive, error) {
	if !pathPresent(dir) {
		return nil, nil
	}
	repo := reader.repo(dir)
	if _, err := repo.RemoteURL(originRemoteName); err != nil {
		if errors.Is(err, gitrepo.ErrRemoteNotConfigured) {
			return nil, nil
		}
		return nil, fmt.Errorf("read the %q remote of %s: %w", originRemoteName, dir, err)
	}
	tags, err := remoteTagsUnder(reader, dir, fabriclayout.OwnerArchiveTagPrefix, 0)
	if err != nil {
		return nil, fmt.Errorf("list the owner archive tags on %q: %w", originRemoteName, err)
	}
	var archives []fabriclayout.OwnerArchive
	for tag, commit := range tags {
		slug, named := fabriccore.OwnerArchiveSlug(tag)
		if !named || !keep(slug) {
			continue
		}
		branch, err := branchOf(slug)
		if err != nil {
			return nil, err
		}
		branchTip, err := remoteHeadTip(repo, dir, branch)
		if err != nil {
			return nil, err
		}
		ns, err := archiveTagNamespaceAt(reader, dir)
		if err != nil {
			return nil, err
		}
		fetch := []string{originRemoteName, ns.Tag(tag)}
		if branchTip != "" {
			fetch = append(fetch, branchTip)
		}
		if _, err := repo.FetchWithArgs(fetch...); err != nil {
			return nil, fmt.Errorf("fetch the tag %s from %q: %w", tag, originRemoteName, err)
		}
		contained := false
		if branchTip != "" {
			if contained, err = isAncestorOrEqual(repo, commit, branchTip); err != nil {
				return nil, fmt.Errorf("compare the tag %s with branch %q on %q: %w", tag, branch, originRemoteName, err)
			}
		}
		if !fabriccore.OwnerArchiveListed(contained, branchTip != "") {
			continue
		}
		if err := createTagAt(repo, tag, commit, side); err != nil {
			return nil, err
		}
		archives = append(archives, fabriclayout.OwnerArchive{Slug: slug, Side: side, Tag: tag, Commit: commit, Branch: branch, Dir: dir})
	}
	return archives, nil
}
