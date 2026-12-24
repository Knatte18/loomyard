// landing.go holds fabric's git steps on a branch a run landed on:
// reads of the landing commits origin lacks, the records hold they cast, and the prime's code-branch push.

package fabricengine

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// heldRecordsRefPrefix prefixes the local ref, one per run whose landing was dropped, that keeps its held records commit.
// No push sends it.
const heldRecordsRefPrefix = "refs/held-records/"

// PushPrimeCodeTip pushes the code branch of the prime to tip, fast-forward only and never forced.
// It sends no commit past tip, and it makes one transport attempt and leaves any retry to the caller.
// A push that cannot reach origin returns an owed *PushFailedError, unrecorded when opts.OwedUnrecorded is set.
// A rejection that stays is recorded as a failed push whose way forward names the landing commits origin lacks.
// It does nothing when opts.SkipGit or opts.SkipPush is set.
// Its pause admission and remote calls go through the gate opts.Context carries, else the process's installed gate.
// The end of opts.Context also ends a remote git call that runs under it.
func PushPrimeCodeTip(prime *lymcwd.Location, tip string, opts SyncOptions) error {
	if opts.SkipGit || opts.SkipPush {
		return nil
	}
	leaveGate, err := pauserecord.AdmitContext(opts.callContext(), pushLockGateOp)
	if err != nil {
		return fmt.Errorf("fabricengine: push the prime's code branch: %w", err)
	}
	defer leaveGate()

	commits, err := landingCommits(newSnapshotReader(prime.HubPath, nil), prime)
	if err != nil {
		return err
	}
	opts.landings = slices.Sorted(maps.Values(commits))
	opts.SingleAttempt = true
	opts.ceiling = tip
	return pushClassified(NewMutations(prime.HubPath), prime.HubPath, fabriclayout.RepoCode, prime.WorktreePath(), opts, nil)
}

// PrimeCodeRefusalStands reports whether a refused-push record stands for the code branch of the prime.
func PrimeCodeRefusalStands(prime *lymcwd.Location) (bool, error) {
	records, err := ListFailedPushes(prime.HubPath)
	if err != nil {
		return false, err
	}
	var codeRecords []fabriclayout.FailedPush
	for _, record := range records {
		if record.Repo == fabriclayout.RepoCode && !fabriccore.IsOwedClass(record.Class) {
			codeRecords = append(codeRecords, record)
		}
	}
	if len(codeRecords) == 0 {
		return false, nil
	}
	branch, err := newSnapshotReader(prime.HubPath, nil).repo(prime.WorktreePath()).CurrentBranch()
	if err != nil {
		return false, fmt.Errorf("fabricengine: read the code branch of %s: %w", prime.WorktreePath(), err)
	}
	return fabriccore.RefusedPushStands(codeRecords, "", branch), nil
}

// ClearPrimeCodeRefusal removes the failed-push record of the prime's code branch, and does nothing when none exists.
func ClearPrimeCodeRefusal(prime *lymcwd.Location) error {
	branch, err := newSnapshotReader(prime.HubPath, nil).repo(prime.WorktreePath()).CurrentBranch()
	if err != nil {
		return fmt.Errorf("fabricengine: read the code branch of %s: %w", prime.WorktreePath(), err)
	}
	return ClearPushFailure(prime.HubPath, fabriclayout.RepoCode, branch)
}

// commitsPastUpstream returns the first-parent commits of branch past its tracking ref, newest first.
// tracked is false for a branch with no tracking ref, which lists none.
func commitsPastUpstream(repo *gitrepo.Repo, dir, branch string) (commits []fabriccore.LogCommit, tracked bool, err error) {
	upstream, ok, err := repo.Upstream(branch)
	if err != nil || !ok {
		return nil, false, err
	}
	commits, err = firstParentLog(repo, upstream+"..refs/heads/"+branch)
	if err != nil {
		return nil, false, fmt.Errorf("fabricengine: list the commits of %s past its tracking ref in %s: %w", branch, dir, err)
	}
	return commits, true, nil
}

// firstParentLog returns the first-parent commits that rev selects, newest first.
func firstParentLog(repo *gitrepo.Repo, rev string) ([]fabriccore.LogCommit, error) {
	messages, err := repo.FirstParentMessages(rev)
	if err != nil {
		return nil, err
	}
	var commits []fabriccore.LogCommit
	for _, message := range messages {
		commits = append(commits, fabriccore.LogCommit{SHA: message.SHA, Message: message.Message})
	}
	return commits, nil
}

// landingCommitsOn returns the landing commits of branch past its tracking ref, keyed by the run each names.
// A run named twice keeps its newest commit.
func landingCommitsOn(repo *gitrepo.Repo, dir, branch string) (map[string]string, error) {
	commits, _, err := commitsPastUpstream(repo, dir, branch)
	if err != nil {
		return nil, err
	}
	return fabriccore.LandingsByRun(commits), nil
}

// LandingCommits returns the landing commits of the branch checked out at l that origin's tracking ref lacks.
// Each is keyed by the run its landing trailer names; only the first-parent chain is read.
// A detached HEAD and a branch with no tracking ref list none, and no network call is made.
func LandingCommits(l *lymcwd.Location) (map[string]string, error) {
	return landingCommits(newSnapshotReader(l.HubPath, nil), l)
}

// landingCommits returns the landing commits of the branch checked out at l that origin's tracking ref lacks.
// Each is keyed by the run its landing trailer names; only the first-parent chain is read.
// A detached HEAD and a branch with no tracking ref list none.
func landingCommits(reader *snapshotReader, l *lymcwd.Location) (map[string]string, error) {
	repo := reader.repo(l.WorktreePath())
	branch, detached, err := repo.HeadRef()
	if err != nil {
		return nil, fmt.Errorf("fabricengine: read the branch of %s: %w", l.WorktreePath(), err)
	}
	if detached {
		return map[string]string{}, nil
	}
	return landingCommitsOn(repo, l.WorktreePath(), branch)
}

// UnsettledLandings returns the landing commits of the branch checked out at l
// that origin's tracking ref lacks and whose run's board entry is not done.
// Each is keyed by the run its landing trailer names; only the first-parent chain is read.
// A worktree that does not exist, a detached HEAD and a branch with no tracking ref list none.
func UnsettledLandings(l *lymcwd.Location) (map[string]string, error) {
	if _, err := os.Stat(l.WorktreePath()); errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	reader := newSnapshotReader(l.HubPath, nil)
	landings, err := landingCommits(reader, l)
	if err != nil {
		return nil, err
	}
	return unsettledOf(reader, l.HubPath, landings)
}

// unsettledOf removes from landings, which is keyed by run, every run whose board entry is done, and returns that map.
func unsettledOf(reader *snapshotReader, hubPath string, landings map[string]string) (map[string]string, error) {
	if len(landings) == 0 {
		return landings, nil
	}
	done, err := landingRunsDone(reader, hubPath, slices.Sorted(maps.Keys(landings)))
	if err != nil {
		return nil, err
	}
	for run := range landings {
		if done[run] {
			delete(landings, run)
		}
	}
	return landings, nil
}

// landingRunsDone returns the entries among slugs that the hub's local board holds as done.
// A done mark not yet committed counts, since the board's file decides for each entry it holds,
// and history only for the entries it lacks.
func landingRunsDone(reader *snapshotReader, hubPath string, slugs []string) (map[string]bool, error) {
	done := map[string]bool{}
	boardDir := fabriclayout.BoltDir(hubPath)
	if _, err := os.Stat(boardDir); errors.Is(err, fs.ErrNotExist) {
		return done, nil
	}
	ledger, _, err := runLedger()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(boardDir, filepath.FromSlash(ledger.File())))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("fabricengine: read the board for the runs %q: %w", slugs, err)
	}
	inFile := map[string]bool{}
	if err == nil {
		runs, err := ledger.Runs(data)
		if err != nil {
			return nil, fmt.Errorf("fabricengine: read the board for the runs %q: %w", slugs, err)
		}
		for _, run := range runs {
			// The first entry of a slug decides.
			if slices.Contains(slugs, run.Slug) && !inFile[run.Slug] {
				inFile[run.Slug], done[run.Slug] = true, run.Ended
			}
		}
	}
	unread := slices.DeleteFunc(slices.Clone(slugs), func(slug string) bool { return inFile[slug] })
	if len(unread) == 0 {
		return done, nil
	}
	ended, err := readEndedSet(reader.repo(boardDir), "HEAD", unread, nil, "")
	if err != nil {
		return nil, err
	}
	for _, slug := range unread {
		done[slug] = ended[slug] == fabriccore.EndedDone
	}
	return done, nil
}

// AheadByOnly reports whether the branch at l is ahead of its tracking ref by commits among tips alone.
// Only first-parent commits count.
// A level branch reads true, and a branch with no tracking ref false.
func AheadByOnly(l *lymcwd.Location, tips []string) (bool, error) {
	return aheadByOnly(newSnapshotReader(l.HubPath, nil), l, tips)
}

// aheadByOnly reports whether the branch at l is ahead of its tracking ref by commits among tips alone.
// Only first-parent commits count.
// A level branch reads true, and a branch with no tracking ref false.
func aheadByOnly(reader *snapshotReader, l *lymcwd.Location, tips []string) (bool, error) {
	repo := reader.repo(l.WorktreePath())
	branch, err := repo.CurrentBranch()
	if err != nil {
		return false, fmt.Errorf("fabricengine: read the branch of %s: %w", l.WorktreePath(), err)
	}
	commits, tracked, err := commitsPastUpstream(repo, l.WorktreePath(), branch)
	if err != nil || !tracked {
		return false, err
	}
	return fabriccore.OnlyTips(commits, tips), nil
}

// KeepHeldRecords keeps commit, a records commit of the run slug, under a local ref of the records repository of pair.
// While the ref stands no push of the run's records sends that commit.
func KeepHeldRecords(pair *lymcwd.Location, slug, commit string) error {
	if err := updateLocalRef(RecordsWorktree(pair), heldRecordsRefPrefix+slug, commit); err != nil {
		return fmt.Errorf("fabricengine: keep the held records commit %s of %q: %w", commit, slug, err)
	}
	return nil
}

// dropHeldRecordsRef deletes the held-records ref of slug; a failure is logged, since a removed pair's ref holds no work.
func dropHeldRecordsRef(l *lymcwd.Location, slug string) {
	root, err := RecordsRepoRoot(l)
	if err == nil {
		err = deleteLocalRef(root, heldRecordsRefPrefix+slug)
	}
	if err != nil {
		logger.Warn("fabricengine: held-records ref of a removed pair not deleted", "slug", slug, "error", err)
	}
}

// OldestUnpushedRecords returns the oldest records commit of pair that no origin branch holds, "" when there is none.
// It reads local refs only.
func OldestUnpushedRecords(pair *lymcwd.Location) (string, error) {
	dir := RecordsWorktree(pair)
	return oldestUnpushed(newSnapshotReader(pair.HubPath, nil).repo(dir), dir)
}

// oldestUnpushed returns the oldest first-parent commit of the records worktree at dir that no origin branch holds.
// It returns "" when there is none.
func oldestUnpushed(repo *gitrepo.Repo, dir string) (string, error) {
	commits, err := repo.Commits(gitrepo.CommitQuery{
		Tips:        []string{"HEAD"},
		HideRefs:    []gitrepo.RefSet{{Glob: "refs/remotes/" + originRemoteName + "/*"}},
		FirstParent: true,
	})
	if err != nil {
		return "", fmt.Errorf("fabricengine: list the unpushed commits of %s: %w", dir, err)
	}
	if len(commits) == 0 {
		return "", nil
	}
	return commits[len(commits)-1], nil
}

// isCheckout reports whether dir holds a usable git checkout; a directory a removal left behind is none.
func isCheckout(dir string) bool {
	geometry, err := dotgit.Read(dir)
	return err == nil && dotgit.IsRepository(geometry)
}

// heldByRefOrLanding returns the records commit of the run slug that git itself holds back.
// The commit the run's held-records ref names comes first.
// Without that ref, a landing of a run not yet done on its parent past origin holds the oldest unpushed records commit.
// It reads local refs only.
// A slug with no records checkout holds nothing, and one with no code checkout holds nothing but by its ref.
func heldByRefOrLanding(reader *snapshotReader, hubPath, slug string) (hold string, held bool, err error) {
	records := weftname.SiblingPath(hubPath, slug)
	if !isCheckout(records) {
		return "", false, nil
	}
	hold, err = reader.repo(records).RefSHA(heldRecordsRefPrefix + slug)
	switch {
	case err == nil:
		return hold, true, nil
	case !errors.Is(err, gitrepo.ErrRefNotFound):
		return "", false, fmt.Errorf("fabricengine: read the held-records ref of %q: %w", slug, err)
	}

	code := filepath.Join(hubPath, slug)
	if !isCheckout(code) {
		return "", false, nil
	}
	pair, err := lymcwd.NamedWorktree(hubPath, slug)
	if err != nil {
		return "", false, err
	}
	origin, found, err := ReadOriginFor(pair, slug)
	if err != nil {
		// A half-made pair has no readable parent, and its removal must still run.
		logger.Warn("fabricengine: origin record not read, so no landing holds the pair's records", "slug", slug, "error", err)
		return "", false, nil
	}
	if !found || origin.ParentBranch == "" {
		return "", false, nil
	}
	landings, err := landingCommitsOn(reader.repo(code), code, origin.ParentBranch)
	if err != nil {
		return "", false, err
	}
	if _, landed := landings[slug]; !landed {
		return "", false, nil
	}
	done, err := landingRunsDone(reader, hubPath, []string{slug})
	if err != nil || done[slug] {
		return "", false, err
	}
	hold, err = oldestUnpushed(reader.repo(records), records)
	if err != nil {
		return "", false, err
	}
	return hold, hold != "", nil
}
