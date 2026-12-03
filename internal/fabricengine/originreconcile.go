// originreconcile.go declares the options and seams a reconcile call takes and holds the reconcile itself.
// It runs the network calls that bring this machine's view of origin up to date.
// It also reads what a branch's verdict against origin's head needs.

package fabricengine

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// defaultAttemptDeadline bounds one remote call of a reconcile whose options name no deadline.
const defaultAttemptDeadline = 20 * time.Second

// ReconcileOptions bounds a reconcile's remote calls, every field injectable.
// The zero value makes one attempt under the default attempt deadline.
// RetryBound and RetryInterval together bound how often the ls-remote pair is retried after a transport failure.
// There is one retry per whole interval in the bound.
// AttemptDeadline bounds each remote call.
// PushLockWait bounds how long a records branch move waits while only its push lock is held, polling once a second;
// zero reads a held push lock as busy at once.
// Sleep waits out one retry interval or one push-lock poll; nil sleeps for real.
// CallHook sees the arguments of every remote call just before it runs.
// VerdictHook runs just before each branch verdict.
// Both are nil in production.
type ReconcileOptions struct {
	RetryBound      time.Duration
	RetryInterval   time.Duration
	AttemptDeadline time.Duration
	PushLockWait    time.Duration
	Sleep           func(time.Duration)
	CallHook        func(args []string)
	VerdictHook     func()
}

// callHook hands the arguments of one remote call to CallHook, if set.
func (o ReconcileOptions) callHook(args []string) {
	if o.CallHook != nil {
		o.CallHook(args)
	}
}

// verdictHook runs VerdictHook, if set.
func (o ReconcileOptions) verdictHook() {
	if o.VerdictHook != nil {
		o.VerdictHook()
	}
}

// attempts returns how many times the ls-remote pair runs at most.
func (o ReconcileOptions) attempts() int {
	if o.RetryInterval <= 0 || o.RetryBound <= 0 {
		return 1
	}
	return 1 + int(o.RetryBound/o.RetryInterval)
}

// The retry bound and interval of a reconcile that a run's start, resume or leftover teardown performs.
const (
	runStartRetryBound    = time.Minute
	runStartRetryInterval = 10 * time.Second
)

// RunStartReconcileOptions returns the options of an origin reconcile that a run performs.
// That covers a run's start, its resume and its leftover teardown.
// An unreachable origin is retried every ten seconds for a minute before the reconcile reports it unreachable.
// The retries run under the hub's remote-refs locks, so the bound is the shortest that still waits out a brief drop.
func RunStartReconcileOptions() ReconcileOptions {
	return ReconcileOptions{RetryBound: runStartRetryBound, RetryInterval: runStartRetryInterval}
}

// deadline returns the bound of one remote call.
func (o ReconcileOptions) deadline() time.Duration {
	if o.AttemptDeadline <= 0 {
		return defaultAttemptDeadline
	}
	return o.AttemptDeadline
}

// sleepFor waits out d through Sleep, or for real when Sleep is nil.
func (o ReconcileOptions) sleepFor(d time.Duration) {
	if o.Sleep != nil {
		o.Sleep(d)
		return
	}
	time.Sleep(d)
}

// OriginSeams carries what a reconcile reaches only by injection.
// fabricengine knows neither a run's driver, nor a parent lock, nor pair teardown.
// LivePair reports whether slug's driver strand, run lock, loop lock or hub pause is live.
// PrimeParentLockFree reads once whether the prime branch's parent lock record is free.
// Teardown removes the local pair of an ended entry.
// OwnerOf answers whether another machine owns an entry; nil reads every entry as owned here.
type OriginSeams struct {
	LivePair            func(slug string) (bool, error)
	PrimeParentLockFree func() (bool, error)
	Teardown            func(fabriclayout.EndedTeardown) (fabriclayout.TeardownReport, error)
	OwnerOf             OwnerReader
}

// OwnerReader answers the owner question over the run ledger's file of the hub at hubPath.
// It returns the effective owner of slug and the subject `lym adopt` takes to move it.
// It also reports whether that owner is another machine.
// An error, including this machine having no name, is returned to the reconcile asking it,
// so no owner is ever compared with an empty name.
type OwnerReader func(hubPath string, ledger []byte, slug string) (owner, subject string, elsewhere bool, err error)

// branchStopWayForward returns the repair step for a judged branch.
// It reads from disk only what the step needs: the directories it names, and the refusal of a blank anchor marker.
// The marker is read through reader.
func branchStopWayForward(reader *snapshotReader, b fabriclayout.BranchOutcome) string {
	readDirs, readMarker := fabriccore.BranchStopReads(b)
	var dirs fabriccore.VerbDirs
	if readDirs {
		dirs = verbDirsOf(b.Worktree, b.CodeWorktree)
	}
	emptyMarkerRefusal := ""
	if readMarker {
		if err := refuseEmptyOwnMarker(reader.repo(b.Worktree), b.Worktree); err != nil {
			emptyMarkerRefusal = err.Error()
		}
	}
	return fabriccore.BranchStopWayForward(b, dirs, emptyMarkerRefusal)
}

// lsRemoteOnce runs the two ls-remote calls once, in parallel.
// A non-transport failure wins over a transport one, so a retrying caller never retries a refusal.
// warpRepo and recordsRepo are the handles on warpDir and recordsDir, opened before the calls run in parallel.
func lsRemoteOnce(warpRepo, recordsRepo *gitrepo.Repo, warpDir, recordsDir string, opts ReconcileOptions) (warp, records map[string]string, err error) {
	var warpErr, recordsErr error
	var wait sync.WaitGroup
	wait.Add(2)
	go func() {
		defer wait.Done()
		warp, warpErr = lsRemoteHeads(warpRepo, fabriclayout.RepoCode, warpDir, opts)
	}()
	go func() {
		defer wait.Done()
		records, recordsErr = lsRemoteHeads(recordsRepo, fabriclayout.RepoRecords, recordsDir, opts)
	}()
	wait.Wait()

	switch {
	case warpErr != nil && !gitexec.IsTransportFailure(warpErr):
		return nil, nil, warpErr
	case recordsErr != nil && !gitexec.IsTransportFailure(recordsErr):
		return nil, nil, recordsErr
	case warpErr != nil:
		return nil, nil, warpErr
	case recordsErr != nil:
		return nil, nil, recordsErr
	}
	return warp, records, nil
}

// lsRemoteHeads returns origin's branch heads of the repository at dir by branch name, under opts' attempt deadline.
// repo is the handle on dir.
func lsRemoteHeads(repo *gitrepo.Repo, side, dir string, opts ReconcileOptions) (map[string]string, error) {
	ns, err := originNamespaceAt(repo, dir)
	if err != nil {
		return nil, err
	}
	args := []string{"ls-remote", originRemoteName, ns.Branch("*")}
	opts.callHook(args)
	listing, err := repo.ListRemote(originRemoteName, gitrepo.RemoteQuery{Patterns: []string{ns.Branch("*")}, Deadline: opts.deadline()})
	if err != nil {
		return nil, fmt.Errorf("read origin's branches of the %s repository at %s: %w", side, dir, err)
	}
	heads := map[string]string{}
	for _, advertised := range listing.Refs {
		if local, mapped := ns.LocalRef(advertised.Name); mapped {
			if name, isBranch := strings.CutPrefix(local, "refs/heads/"); isBranch {
				heads[name] = advertised.SHA
			}
		}
	}
	return heads, nil
}

// fetchMovedHeads fetches the branches named in heads in one fetch, and updates each one's tracking ref.
// heads maps a branch name to origin's head for it.
// A caller passes only the branches whose head differs from the local tracking ref.
// The tracking ref is forced, since origin may have rewound or rewritten the branch.
// The caller holds the repository's remote-refs lock, which this fetch does not take.
// With `judgeOnly` it fetches the objects by SHA into no ref and writes no FETCH_HEAD, so a dry run moves nothing.
// No head makes no call.
// opts' call hook sees the fetch's arguments.
// repo is the handle on dir.
func fetchMovedHeads(repo *gitrepo.Repo, dir string, heads map[string]string, judgeOnly bool, opts ReconcileOptions) error {
	if len(heads) == 0 {
		return nil
	}
	branches := make([]string, 0, len(heads))
	for branch := range heads {
		branches = append(branches, branch)
	}
	sort.Strings(branches)

	args := []string{"fetch"}
	if judgeOnly {
		args = append(args, "--refmap=", "--no-write-fetch-head", originRemoteName)
		for _, branch := range branches {
			args = append(args, heads[branch])
		}
	} else {
		ns, err := originNamespaceAt(repo, dir)
		if err != nil {
			return err
		}
		args = append(args, originRemoteName)
		for _, branch := range branches {
			args = append(args, fmt.Sprintf("+%s:%s", ns.Branch(branch), originRefPrefix+branch))
		}
	}
	opts.callHook(args)
	if _, err := repo.FetchUnderHeldRemoteRefs(args[1:]...); err != nil {
		return fmt.Errorf("fetch the moved branches %s from origin into %s: %w", strings.Join(branches, " "), dir, err)
	}
	return nil
}

// judgeBranch reads into facts, through reader, what the verdict on a branch of repoDir against origin's head needs.
// It stops at the first read that settles the verdict, and reads nothing of a branch origin does not hold.
// A code branch is read through the reflog of its tracking ref.
// A branch that is absent locally is an error.
func judgeBranch(reader *snapshotReader, repoDir string, facts *fabriccore.BranchFacts) error {
	if facts.OriginHead == "" {
		return nil
	}
	fail := func(err error) error {
		return fmt.Errorf("judge branch %s in %s: %w", facts.Branch, repoDir, err)
	}

	repo := reader.repo(repoDir)
	localTip, err := reader.branchTip(repoDir, facts.Branch)
	if err != nil {
		return fail(err)
	}
	if localTip == "" {
		return fail(fmt.Errorf("%w: refs/heads/%s", gitrepo.ErrRefNotFound, facts.Branch))
	}
	facts.LocalTip = localTip
	if localTip == facts.OriginHead {
		return nil
	}

	if facts.Repo == fabriclayout.RepoCode {
		earlier, err := trackingReflog(repo, repoDir, originRefPrefix+facts.Branch)
		if err != nil {
			return fail(err)
		}
		kind, dropped, err := classifyRewrite(repo, localTip, facts.OriginHead, earlier)
		if err != nil {
			return fail(err)
		}
		if kind == fabriccore.RewriteRewound {
			facts.Rewound, facts.Dropped = true, dropped
			return nil
		}
		facts.Rewritten = kind == fabriccore.RewriteRewritten
	}

	counts, err := repo.AheadBehind(localTip, facts.OriginHead)
	if err != nil {
		return fail(err)
	}
	if facts.Behind = counts.Ahead == 0; facts.Behind {
		return nil
	}
	facts.Ahead = counts.Behind == 0
	return nil
}

// originTargets reads, through reader, what the choice of the scope's judged branches takes.
// It returns the targets fabriccore chooses that have an origin tracking ref.
// It also returns the slug of every pair the scope covers and the repository directories the network calls run in.
// The last result is whether the run scope's own pair is absent.
// A detached code worktree's marker that cannot be read is logged and passed on as an unread marker.
func originTargets(reader *snapshotReader, l *lymcwd.Location, scope fabriclayout.ReconcileScope) (targets []fabriccore.OriginTarget, pairs []string, warpDir, recordsDir string, absent bool, err error) {
	facts := fabriccore.OriginTargetFacts{
		Scope:            scope,
		BoltDir:          fabriclayout.BoltDir(l.HubPath),
		DetachedBranches: map[string]string{},
		UnreadMarkers:    map[string]bool{},
		RecordsSiblings:  map[string]string{},
	}
	if facts.CodeEntries, err = List(l.AnchorPath()); err != nil {
		return nil, nil, "", "", false, err
	}
	if facts.RecordsDir, err = RecordsRepoRoot(l); err != nil {
		return nil, nil, "", "", false, err
	}
	if facts.RecordsEntries, err = List(facts.RecordsDir); err != nil {
		return nil, nil, "", "", false, err
	}
	if scope.Run != "" {
		facts.OwnWorktree = WorktreePath(l, scope.Run)
	}
	for _, entry := range facts.CodeEntries {
		worktree := filepath.FromSlash(entry.Path)
		facts.RecordsSiblings[entry.Path] = RecordsWorktreePath(l, filepath.Base(filepath.Clean(worktree)))
		if entry.Prunable || entry.Branch != detachedBranch {
			continue
		}
		_, branch, marked, err := markedWorktree(worktree)
		if err != nil {
			logger.Warn("fabricengine: a detached worktree's marker cannot be read, so its branches are not judged", "worktree", entry.Path, "cause", err)
			facts.UnreadMarkers[entry.Path] = true
			continue
		}
		if !marked {
			branch = ""
		}
		facts.DetachedBranches[entry.Path] = branch
	}

	choice := fabriccore.ChooseOriginTargets(facts)
	if choice.ReadParent {
		origin, found, err := ReadOriginFor(l, scope.Run)
		if err != nil {
			return nil, nil, "", "", false, err
		}
		facts.ParentRead = true
		if found {
			facts.ParentBranch = origin.ParentBranch
		}
		choice = fabriccore.ChooseOriginTargets(facts)
	}
	if choice.Refusal != nil {
		return nil, nil, "", "", false, choice.Refusal
	}
	for i := range choice.Targets {
		target := &choice.Targets[i]
		sha, err := reader.refTip(target.RepoDir, originRefPrefix+target.Branch)
		if err != nil {
			return nil, nil, "", "", false, err
		}
		if sha == "" {
			continue
		}
		target.Tracking, target.TrackingFound = sha, true
	}
	return fabriccore.TrackedOriginTargets(choice.Targets), choice.Pairs, choice.CodeDir, facts.RecordsDir, choice.Absent, nil
}

// ReconcileOrigin judges this machine's local branches against origin.
// It runs one ls-remote per repository and fetches only the heads origin moved.
// It holds each repository's remote-refs lock from the ls-remote through the branch verdicts,
// so no push's tracking-ref write lands between them and a push in flight is never judged a rewind.
// It returns the verdict on each branch, and on each entry whose pair has a batten run record.
// A pair whose code worktree is detached under a detach marker is judged by the marker's branch,
// and no move touches its code branch.
// It reads the ended set and tears down, through the seam, the local pair of each run origin has ended.
// That happens before any branch moves.
// A judge-only scope reports those teardowns and runs none.
// It also asks the owner seam which recorded entries another machine owns, over origin's Bolt tip.
// It reports those as owned_elsewhere.
// A judge-only scope stops there.
// Any other scope then moves each branch behind origin.
// A branch moves by a fast-forward of its checkout, or by a replay of a records branch's local commits.
// An entry owned elsewhere has its fast-forwards moved and its records branch left unreplayed.
// A branch a live pair, a held lock or a dirty path keeps from moving is reported as such and left where it was;
// a held records push lock is first waited on for up to opts' PushLockWait.
// No branch is ever reset, rebased or pushed.
// A moving scope also clears the failed-push record of each branch that is absent locally.
// A transport failure that outlasts the retry bound sets the report's Unreachable.
// Nothing is judged against origin or moved in that case.
// The error is nil in that case.
// Any other failure of ls-remote, or a failed fetch after both ls-remote calls answered, is returned as the error.
// Nothing is judged or moved in that case.
// seams is what the moves and the teardowns reach by injection.
// It refuses before it reads origin when a required seam it would use is not installed.
func ReconcileOrigin(l *lymcwd.Location, scope fabriclayout.ReconcileScope, seams OriginSeams, opts ReconcileOptions) (res fabriclayout.OriginReport, err error) {
	rec := NewMutations(l.HubPath)
	defer func() {
		res.Mutations = fabriclayout.MutationsOf(append(res.Mutations.Entries(), rec.Snapshot().Entries()...))
	}()

	reader, snapshot, err := judgeAgainstOrigin(l, scope, opts)
	if err != nil {
		return res, err
	}
	if !snapshot.Stores[fabriccore.StoreCode].OriginRead {
		res.Unreachable = true
		return res, nil
	}
	for _, facts := range snapshot.Reconcile.Targets {
		outcome := fabriccore.JudgeBranch(facts)
		outcome.WayForward = branchStopWayForward(reader.reads, outcome)
		res.Branches = append(res.Branches, outcome)
	}
	targets, pairs, pairAbsent := reader.targets, snapshot.Reconcile.Pairs, snapshot.Reconcile.PairAbsent

	recorded, err := recordedPairs(l, pairs)
	if err != nil {
		return res, err
	}
	runs, err := recordedRuns(l, scope)
	if err != nil {
		return res, err
	}
	owners, subjects, err := readOriginOwners(reader.reads, l, seams, targets, res.Branches, recorded)
	if err != nil {
		return res, err
	}
	ended, err := readOriginEnded(reader.reads, l, targets, res.Branches, runs)
	if err != nil {
		return res, err
	}
	if err := reconcileEnded(l, scope, seams, onlyRuns(ended, runs), &res); err != nil {
		return res, err
	}
	endedEntries := res.Entries
	res.Entries = nil

	if !scope.JudgeOnly {
		mover := &originMover{reads: reader.reads, rec: rec, l: l, scope: scope, seams: seams, opts: opts, ended: ended, targets: targets, outcomes: res.Branches, live: map[string]bool{}, ownedByEnded: endedLocalSlugs(endedEntries, scope.Run), owners: owners}
		if err := mover.moveAll(pairs); err != nil {
			return res, err
		}
		res.Branches = fabriccore.WithoutRemovedPairs(res.Branches, endedEntries)
		if err := clearStalePushFailures(l.HubPath); err != nil {
			return res, err
		}
	}

	res.Entries = fabriccore.MergeEndedEntries(fabriccore.ClassifyEntries(scope, recorded, res.Branches, owners, subjects), endedEntries)
	if pairAbsent {
		for i := range res.Entries {
			if res.Entries[i].Slug == scope.Run {
				res.Entries[i].PairAbsent = true
			}
		}
	}
	return res, nil
}

// judgeAgainstOrigin runs the rule that judges the scope's branches against origin.
// It returns the reader, holding the targets, and the snapshot the rule's phases read;
// a snapshot whose origin was never read is of an unreachable origin.
// It holds both repositories' remote-refs locks, the code repository's first, from the read of origin until it returns.
// A fetch of either repository therefore finishes before origin is read, or starts after every branch's reads.
// The same holds for the tracking-ref write that follows a push's transfer.
// The locks are held through the retries of an unreachable origin, bounded by opts' RetryBound,
// so it blocks every fetch and every push's tracking-ref write of both repositories for that bound.
func judgeAgainstOrigin(l *lymcwd.Location, scope fabriclayout.ReconcileScope, opts ReconcileOptions) (*reconcileReader, fabriccore.Snapshot, error) {
	judge := &reconcileReader{l: l, scope: scope, opts: opts}
	reader := judge.reader()
	var releases []func() error
	releaseAll := func() {
		for _, release := range slices.Backward(releases) {
			_ = release()
		}
		releases = nil
	}
	// The directories to lock are the ones the pre-lock read found.
	var codeDir, recordsDir string
	reader.publishing(func(snapshot *fabriccore.Snapshot) {
		codeDir, recordsDir = snapshot.Reconcile.CodeDir, snapshot.Reconcile.RecordsDir
	})
	lock := func(phase fabriccore.Phase) (func(), error) {
		if phase != fabriccore.PhaseOrigin {
			return func() {}, nil
		}
		for _, dir := range []string{codeDir, recordsDir} {
			release, err := reader.repo(dir).HoldRemoteRefs()
			if err != nil {
				releaseAll()
				return nil, err
			}
			releases = append(releases, release)
		}
		return releaseAll, nil
	}
	start := fabriccore.Answer{Phase: fabriccore.PhasePreLock, Read: []fabriccore.Field{fabriccore.FieldSeams, fabriccore.FieldReconcileTargets}}
	snapshot, err := runRule(fabriccore.OriginJudge, start, reader, lock, nil, opts.sleepFor)
	return judge, snapshot, err
}

// readOriginOwners asks seams.OwnerOf, once per slug, whether another machine owns the entry.
// It reads the run ledger's file at origin's fetched Bolt tip.
// It returns the owner and the adopt subject of each slug read as owned elsewhere.
// It returns nothing for a hub with no Bolt target, no origin head or no OwnerOf seam.
// It returns ErrReplayerMissing when it would read the ledger and none is registered.
// The tip's objects are present even for a judge-only scope, which fetches them by SHA,
// so a dry run reads owners too and moves nothing.
// A seam error is returned, so no verdict is ever compared with an empty machine name.
// The Bolt worktree is read through reader.
func readOriginOwners(reader *snapshotReader, l *lymcwd.Location, seams OriginSeams, targets []fabriccore.OriginTarget, outcomes []fabriclayout.BranchOutcome, slugs []string) (owners, subjects map[string]string, err error) {
	boltIndex := slices.IndexFunc(targets, func(target fabriccore.OriginTarget) bool { return target.Repo == fabriclayout.RepoBolt })
	if seams.OwnerOf == nil || len(slugs) == 0 || boltIndex < 0 || outcomes[boltIndex].OriginHead == "" {
		return nil, nil, nil
	}
	ledger, _, err := runLedger()
	if err != nil {
		return nil, nil, err
	}
	ledgerBytes, err := blobAt(reader.repo(targets[boltIndex].Worktree), outcomes[boltIndex].OriginHead, ledger.File())
	if err != nil {
		return nil, nil, fmt.Errorf("fabricengine: read %s at origin's Bolt tip: %w", ledger.File(), err)
	}

	owners = map[string]string{}
	subjects = map[string]string{}
	for _, slug := range slugs {
		owner, subject, elsewhere, err := seams.OwnerOf(l.HubPath, ledgerBytes, slug)
		if err != nil {
			return nil, nil, fmt.Errorf("fabricengine: read the owner of %s: %w", slug, err)
		}
		if elsewhere {
			owners[slug] = owner
			subjects[slug] = subject
		}
	}
	return owners, subjects, nil
}
