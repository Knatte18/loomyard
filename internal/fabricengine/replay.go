// replay.go holds the records replay, which brings a records branch level with a moved origin.
// It holds the replay's reads and actions, including which runs origin has ended and this machine's landing has reached.

package fabricengine

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// EndedHandedOver marks, in the EndedSet of a prime's records replay, a run this machine handed over to another.
const EndedHandedOver = fabriccore.EndedHandedOver

// setAsideTagPrefix is the prefix of the local tag that keeps a set-aside commit; it never reads as an archive tag.
const setAsideTagPrefix = "set-aside/"

// restoreFailedSlug stands in place of a run's slug in the tag that keeps a tip git refused to reset back to.
const restoreFailedSlug = "restore-failed"

// ErrReplayConflict is returned by a records replay that stopped on a commit it could not apply.
// The starting tip is restored.
var ErrReplayConflict error = errors.New("records replay stopped on a conflict")

// ErrReplayDirty is returned by a records replay that refused over an uncommitted tracked change.
// The change lies on a path the replay would touch, and the branch is unmoved.
var ErrReplayDirty error = errors.New("records replay refused over an uncommitted change")

// errReplayMoveFailed marks a failed move of a replayed branch that may have left files of the move in the checkout.
var errReplayMoveFailed = errors.New("git failed to move the branch and may have left files of the move in the checkout")

// failedReplayMove returns the error of a failed move of repo's branch from startTip to endTip, which cause holds.
// The error matches errReplayMoveFailed unless the checkout is read to hold no uncommitted file the move rewrites.
func failedReplayMove(repo *gitrepo.Repo, startTip, endTip string, cause error) error {
	rewritten, diffErr := diffNames(repo, startTip, endTip, nil)
	changed, statusErr := repo.WorktreeChangedFiles()
	untouched := diffErr == nil && statusErr == nil &&
		!slices.ContainsFunc(changed, func(file string) bool { return slices.Contains(rewritten, file) })
	if untouched {
		return fmt.Errorf("move the branch to the replayed tip %s: %w", endTip, cause)
	}
	return fmt.Errorf("move the branch to the replayed tip %s: %w: %w", endTip, errReplayMoveFailed, cause)
}

// replayConflict is the error for a pick that does not apply cleanly; errors.Is reports it as ErrReplayConflict.
type replayConflict struct {
	commit string
	paths  []string
	cause  error
}

// Error implements error.
func (e *replayConflict) Error() string {
	return fmt.Sprintf("%s: commit %s conflicts on %s", ErrReplayConflict, e.commit, fabriccore.JoinOrNone(e.paths))
}

// Is reports whether target is ErrReplayConflict.
func (e *replayConflict) Is(target error) bool { return target == ErrReplayConflict }

// Unwrap returns the underlying cause of the conflict.
func (e *replayConflict) Unwrap() error { return e.cause }

// EndedSet maps the slug of each run origin has ended to how it ended.
// "done" marks a run the ledger holds as ended, and "removed" one pruned or deleted before it ended.
type EndedSet map[string]string

// SetAsideCommit is a local commit a replay did not re-apply, kept under a local tag.
type SetAsideCommit = fabriccore.ReplaySetAside

// ReplayOutcome reports what a records replay did with the local commits origin lacked.
type ReplayOutcome = fabriccore.ReplayResult

// addLedgerCreatedStamps adds to created the stamp of each run the ledger holds at head that keep admits.
// A run that already has a stamp keeps it unless overwrite is set.
func addLedgerCreatedStamps(repo *gitrepo.Repo, ledger RunLedger, head string, created map[string]string, overwrite bool, keep func(slug string) bool) error {
	runs, err := ledgerRunsAt(repo, ledger, head)
	if err != nil {
		return fmt.Errorf("%s at %s: %w", ledger.File(), head, err)
	}
	for _, run := range runs {
		if run.Created.IsZero() || !keep(run.Slug) {
			continue
		}
		if _, stamped := created[run.Slug]; stamped && !overwrite {
			continue
		}
		created[run.Slug] = run.Created.UTC().Format(time.RFC3339)
	}
	return nil
}

// ledgerRunsAt reads the runs the ledger's file holds at rev, none when the file is absent there.
func ledgerRunsAt(repo *gitrepo.Repo, ledger RunLedger, rev string) ([]fabriclayout.LedgerRun, error) {
	data, err := blobAt(repo, rev, ledger.File())
	if err != nil {
		return nil, err
	}
	return ledger.Runs(data)
}

// readEndedSet reads which of slugs origin has ended, as of boltRef, origin's Bolt tip as last fetched in repo.
// A slug with a stamp in localCreated matches only a run carrying the same stamp,
// so a pruned slug reused by a run only the local ledger holds is never ended.
// A non-empty floor is the commit of origin's history the local commits start from,
// and the ledger there stands for every older commit,
// unless a slug with no stamp is missing from the ledger at boltRef.
// It runs no network call.
func readEndedSet(repo *gitrepo.Repo, boltRef string, slugs []string, localCreated map[string]string, floor string) (EndedSet, error) {
	ledger, _, err := runLedger()
	if err != nil {
		return nil, err
	}
	tip, err := repo.ResolveSHA(boltRef)
	if err != nil {
		return nil, fmt.Errorf("read the ended set: %w", err)
	}
	facts := fabriccore.EndedSetFacts{Slugs: slugs, Created: localCreated, Tip: tip, Floor: floor}
	for {
		read, ended, done := fabriccore.EndedSetNext(facts)
		if done {
			return ended, nil
		}
		if err := readEndedStep(repo, ledger, read, &facts); err != nil {
			return nil, err
		}
	}
}

// endedHistoryPageSize is how many commits of the ledger file's history one read of the ended set takes.
const endedHistoryPageSize = 64

// readEndedStep reads into facts the one piece of the ledger that read names.
func readEndedStep(repo *gitrepo.Repo, ledger RunLedger, read fabriccore.Field, facts *fabriccore.EndedSetFacts) error {
	switch {
	case read == fabriccore.FieldEndedTip:
		runs, err := ledgerRunsAt(repo, ledger, facts.Tip)
		if err != nil {
			return fmt.Errorf("read the ended set: %s at %s: %w", ledger.File(), facts.Tip, err)
		}
		facts.TipRuns, facts.TipRead = runs, true
	case len(facts.HistoryRuns) == len(facts.History):
		return readEndedHistoryPage(repo, ledger, facts)
	default:
		sha := facts.History[len(facts.HistoryRuns)]
		runs, err := ledgerRunsAt(repo, ledger, sha)
		if err != nil {
			return fmt.Errorf("read the ended set: %s at %s: %w", ledger.File(), sha, err)
		}
		facts.HistoryRuns = append(facts.HistoryRuns, runs)
	}
	return nil
}

// readEndedHistoryPage appends to facts the next page of the commits that changed the ledger's file, newest first.
// A page shorter than endedHistoryPageSize ends the history, and the floor, when facts names one, is appended last.
func readEndedHistoryPage(repo *gitrepo.Repo, ledger RunLedger, facts *fabriccore.EndedSetFacts) error {
	// A later page starts its walk at the last commit read, which changed the file and so heads the page and is dropped.
	start, limit, overlap := facts.Tip, endedHistoryPageSize, 0
	if read := len(facts.History); read > 0 {
		start, limit, overlap = facts.History[read-1], endedHistoryPageSize+1, 1
	}
	floor := fabriccore.EndedHistoryFloor(*facts)
	page, err := repo.FirstParentPathCommits(start, ledger.File(), limit, floor)
	if err != nil {
		return fmt.Errorf("read the ended set: history of %s at %s: %w", ledger.File(), start, err)
	}
	page = page[overlap:]
	facts.History = append(facts.History, page...)
	if facts.HistoryEnded = len(page) < endedHistoryPageSize; facts.HistoryEnded && floor != "" {
		facts.History = append(facts.History, floor)
	}
	return nil
}

// endedWalkFloor returns the commit of origin's history that the board's own commits, local, start from.
// It is empty when none is known.
// start is empty unless that commit is already known.
func endedWalkFloor(repo *gitrepo.Repo, local []string, start string) (string, error) {
	firstParents := make(map[string]string, len(local))
	for _, sha := range local {
		parent, err := firstParent(repo, sha)
		if err != nil {
			return "", err
		}
		firstParents[sha] = parent
	}
	return fabriccore.EndedWalkFloor(firstParents, start), nil
}

// warnFinalizeUnread warns that the Finalize state of slug's run could not be read, so its landing counts as entered.
func warnFinalizeUnread(slug string, err error) {
	logger.Warn("fabricengine: the run's Finalize state could not be read, so its landing counts as entered", "slug", slug, "error", err)
}

// logLeftToLanding logs that slug's run, which origin has ended, is left to this machine's own landing.
func logLeftToLanding(slug string) {
	logger.Info("fabricengine: a run origin has ended is left to this machine's own landing", "slug", slug)
}

// finalizeRowsAt reads the status record at path, and reports false for an absent file.
func finalizeRowsAt(path string) (fabriclayout.RunStatusRows, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return fabriclayout.RunStatusRows{}, false, nil
	}
	if err != nil {
		return fabriclayout.RunStatusRows{}, false, err
	}
	rows, err := installedStatusCodec.Load().Rows(data)
	if err != nil {
		return fabriclayout.RunStatusRows{}, false, fmt.Errorf("decode %s: %w", path, err)
	}
	return rows, true, nil
}

// pairFinalizeRows reads the status of slug's run in its own pair, reporting false with no location when no pair stands.
func pairFinalizeRows(l *lymcwd.Location, slug string) (*lymcwd.Location, fabriclayout.RunStatusRows, bool, error) {
	none := fabriclayout.RunStatusRows{}
	pairPath := filepath.Join(l.HubPath, slug)
	if _, err := os.Stat(pairPath); os.IsNotExist(err) {
		return nil, none, false, nil
	} else if err != nil {
		return nil, none, false, err
	}
	pairLocation, err := lymcwd.ResolveWorktree(pairPath)
	if err != nil {
		return nil, none, false, err
	}
	paths := installedRunRecordPaths.Load()
	rows, found, err := finalizeRowsAt(paths.StatusFile(pairLocation, paths.SelfRunID))
	return pairLocation, rows, found, err
}

// primeFinalizeRows reads the status of slug's run in the prime worktree, reporting false for an absent status file.
func primeFinalizeRows(l *lymcwd.Location, slug string) (fabriclayout.RunStatusRows, bool, error) {
	none := fabriclayout.RunStatusRows{}
	primeName, err := PrimeName(l)
	if err != nil {
		return none, false, err
	}
	primeLocation, err := lymcwd.ResolveWorktree(filepath.Join(l.HubPath, primeName))
	if err != nil {
		return none, false, err
	}
	return finalizeRowsAt(installedRunRecordPaths.Load().StatusFile(primeLocation, slug))
}

const (
	localParentRefPrefix = "refs/heads/"
	originRefPrefix      = "refs/remotes/" + originRemoteName + "/"
)

// parentHoldsTaskWorkAt reports whether the pair's parent branch holds the work of the pair's task branch.
// A pair with a detach marker is judged at the marker's branch, never at its HEAD.
// The parent branch is read under refPrefix, and a parent with no ref under originRefPrefix reads false.
// The work of a beam's merge task is the merge itself, so its parent holds it only with the task's head as an ancestor.
// Any other task's work is held once merging it would change no file.
func parentHoldsTaskWorkAt(reader *snapshotReader, l, pairLocation *lymcwd.Location, slug, refPrefix string) (bool, error) {
	origin, found, err := ReadOriginFor(l, slug)
	if err != nil {
		return false, err
	}
	if !found {
		return false, fmt.Errorf("the pair %s has no origin record naming its parent branch", slug)
	}
	pair, err := newPaired(reader, pairLocation.WorktreePath(), RecordsWorktree(pairLocation))
	if err != nil {
		return false, err
	}
	marked, stands, err := ReadDetachMarker(pairLocation)
	if err != nil {
		return false, err
	}
	var taskHead string
	if stands {
		taskHead, err = markedBranchTip(reader, pairLocation, marked)
	} else {
		taskHead, err = reader.headCommit(pairLocation.WorktreePath())
	}
	if err != nil {
		return false, err
	}
	parentRef := refPrefix + origin.ParentBranch
	if refPrefix == originRefPrefix {
		tip, err := reader.refTip(pairLocation.WorktreePath(), parentRef)
		if err != nil {
			return false, err
		}
		if tip == "" {
			return false, nil
		}
	}
	mergeTask, err := isBeamMergeTask(l, slug, origin)
	if err != nil {
		return false, err
	}
	if mergeTask {
		return pair.IsAncestor(taskHead, parentRef)
	}
	return pair.HoldsWork(parentRef, taskHead)
}

// isBeamMergeTask reports whether slug, whose origin record is origin, names a merge task forked from a beam.
func isBeamMergeTask(l *lymcwd.Location, slug string, origin fabriclayout.Origin) (bool, error) {
	if !fabriclayout.IsMergeTaskSlug(slug) || origin.ParentWorktree == "" {
		return false, nil
	}
	parent, found, err := ReadOriginFor(l, origin.ParentWorktree)
	if err != nil {
		return false, fmt.Errorf("read whether the parent of %s is a beam: %w", slug, err)
	}
	return found && parent.Beam, nil
}

// ParentHoldsTaskWork reports whether the pair's local parent branch already holds the work of the pair's task branch.
func ParentHoldsTaskWork(handles *RepoHandles, l, pairLocation *lymcwd.Location, slug string) (bool, error) {
	return parentHoldsTaskWorkAt(sharedSnapshotReader(l.HubPath, handles), l, pairLocation, slug, localParentRefPrefix)
}

// withoutFinalizeEntered returns the part of ended whose slugs this machine's own landing has not reached,
// so a replay never sets aside the commits of a run this machine landed.
// A set holding a run other than EndedHandedOver needs the run-records paths and the status codec.
func withoutFinalizeEntered(reader *snapshotReader, l *lymcwd.Location, ended EndedSet) (EndedSet, error) {
	run := &replayRead{l: l, narrowed: fabriccore.NarrowedSlugs(ended), facts: fabriccore.ReplayFacts{Ended: ended}}
	if len(run.narrowed) == 0 {
		return ended, nil
	}
	if err := refuseUnsuppliedSeams(fabriccore.SeamRunRecordPaths, fabriccore.SeamStatusCodec); err != nil {
		return nil, err
	}
	for {
		switch fabriccore.NextFinalizeRead(run.facts) {
		case fabriccore.FieldFinalizePair:
			run.readFinalizePair()
		case fabriccore.FieldFinalizeParent:
			run.readFinalizeParent(reader)
		case fabriccore.FieldFinalizePrime:
			run.readFinalizePrime()
		default:
			live := fabriccore.LiveEnded(run.facts)
			for _, slug := range run.narrowed {
				if _, stays := live[slug]; !stays {
					logLeftToLanding(slug)
				}
			}
			return live, nil
		}
	}
}

// sortedSlugs returns the slugs of ended in ascending order.
func sortedSlugs(ended EndedSet) []string {
	slugs := make([]string, 0, len(ended))
	for slug := range ended {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	return slugs
}

// runDirInRecords returns slug's record directory as a records-repository-relative slash path.
func runDirInRecords(l *lymcwd.Location, slug string) string {
	runDir := installedRunRecordPaths.Load().RunDirRel(l, slug)
	return pathpkg.Clean(pathpkg.Join(filepath.ToSlash(l.AnchorRel), filepath.ToSlash(runDir)))
}

// replayAhead returns the commits the checkout at dir holds over upstream, oldest first, and its current tip.
// It returns no commit when upstream holds nothing the checkout lacks, since there is nothing to replay then.
func replayAhead(reader *snapshotReader, dir, upstream string) (tip string, ahead []string, err error) {
	repo := reader.repo(dir)
	tip, err = reader.headCommit(dir)
	if err != nil {
		return "", nil, err
	}
	behind, err := repo.CommitsNotIn(upstream, tip)
	if err != nil {
		return "", nil, err
	}
	if len(behind) == 0 {
		return tip, nil, nil
	}
	ahead, err = repo.CommitsNotIn(tip, upstream)
	if err != nil {
		return "", nil, err
	}
	slices.Reverse(ahead)
	return tip, ahead, nil
}

// replayRequest builds the destructive gate's request for a records replay of target.
// It refuses a tracked change on touched.
func replayRequest(repo *gitrepo.Repo, target string, ownership pathOwnership, touched []string) pathRequest {
	slices.Sort(touched)
	return pathRequest{
		what:      "replay local commits onto origin",
		container: filepath.Dir(target),
		target:    target,
		ownership: ownership,
		dirtiness: dirtyTrackedOn(repo, slices.Compact(touched)),
		force:     false,
	}
}

// replayWeft brings a weft worktree's branch level with upstream when both moved, under its caller's locks.
// It refuses with ErrReplayDirty when a tracked change sits on a path the local commits touch.
// A conflict returns ErrReplayConflict with the starting tip restored.
func replayWeft(rec *Mutations, l *lymcwd.Location, worktree, upstream string, ended EndedSet) (ReplayOutcome, error) {
	_, outcome, err := runReplay(rec, l, fabriccore.ReplayFacts{Store: fabriccore.StoreRecords, Dir: worktree, Upstream: upstream, Ended: ended})
	return outcome, err
}

// setAsideTag puts the local tag `set-aside/<slug>/<short sha>` on sha, and returns its name.
// A tag already on sha is kept.
// An empty slug is a set-aside of the run ledger, which has no run to name, and takes `replayer/<ledger name>`.
// The tag is made in repo's common directory, and KindTagCreated is appended once it exists.
func setAsideTag(rec *Mutations, reader *snapshotReader, repo *gitrepo.Repo, slug, sha string) (string, error) {
	if slug == "" {
		_, ledgerName, err := runLedger()
		if err != nil {
			return "", fmt.Errorf("tag set-aside commit %s: %w", sha, err)
		}
		slug = "replayer/" + ledgerName
	}
	tag := setAsideTagPrefix + slug + "/" + sha[:fabriclayout.ArchiveTagSHALen]
	commonDir, err := repo.CommonDir()
	if err != nil {
		return "", fmt.Errorf("tag set-aside commit %s: %w", sha, err)
	}
	common := reader.repo(commonDir)
	existing, found, err := common.RefObject("refs/tags/" + tag)
	if err != nil {
		return "", fmt.Errorf("look up set-aside tag %q: %w", tag, err)
	}
	switch {
	case !found:
		if err := common.CreateTag(tag, sha); err != nil {
			return "", fmt.Errorf("create set-aside tag %q at %s: %w", tag, sha, err)
		}
	case existing != sha:
		return "", fmt.Errorf("set-aside tag %q already exists at %s, not %s", tag, existing, sha)
	}
	rec.Append(fabriclayout.KindTagCreated, filepath.Dir(commonDir), tag)
	return tag, nil
}

// blobAt returns the bytes of rel at rev, nil when the file is absent there, and nil for an empty rev.
func blobAt(repo *gitrepo.Repo, rev, rel string) ([]byte, error) {
	if rev == "" {
		return nil, nil
	}
	data, err := repo.FileAtRevision(rev, rel)
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return nil, nil
	}
	return data, err
}

// firstParent returns the first parent of the commit sha, empty for a commit with no parent.
func firstParent(repo *gitrepo.Repo, sha string) (string, error) {
	parents, err := repo.CommitParents(sha)
	if err != nil || len(parents) == 0 {
		return "", err
	}
	return parents[0], nil
}

// commitLedgerRuns returns the slugs of the runs a commit of paths touches, as the run ledger judges them.
// The ledger sees nil for both versions of its file when paths leaves the file alone.
func commitLedgerRuns(repo *gitrepo.Repo, ledger RunLedger, sha, parent string, paths []string) ([]string, error) {
	var before, after []byte
	if slices.Contains(paths, ledger.File()) {
		var err error
		if before, err = blobAt(repo, parent, ledger.File()); err != nil {
			return nil, err
		}
		if after, err = blobAt(repo, sha, ledger.File()); err != nil {
			return nil, err
		}
	}
	slugs, err := ledger.CommitRuns(before, after, paths)
	if err != nil {
		return nil, fmt.Errorf("runs of commit %s: %w", sha, err)
	}
	return slugs, nil
}

// localLedgerRuns returns the sorted slugs of the runs the local commits ahead change, and their created stamps.
// A stamp is the one the ledger holds at head; for a run head no longer holds, it is the one a local commit held.
// With no run ledger registered, a commit that touches a path a registered replayer claims returns ErrReplayerMissing.
func localLedgerRuns(repo *gitrepo.Repo, head string, ahead []string) (slugs []string, created map[string]string, err error) {
	ledger, _, ledgerErr := runLedger()
	seen := map[string]bool{}
	var ledgerCommits []string
	for _, sha := range ahead {
		detail, err := repo.CommitDetail(sha)
		if err != nil {
			return nil, nil, err
		}
		claimed := slices.DeleteFunc(slices.Clone(detail.Paths), func(path string) bool { _, held := claimantOf(path); return !held })
		if len(claimed) == 0 {
			continue
		}
		if ledgerErr != nil {
			return nil, nil, ledgerErr
		}
		parent, err := firstParent(repo, sha)
		if err != nil {
			return nil, nil, err
		}
		changed, err := commitLedgerRuns(repo, ledger, sha, parent, claimed)
		if err != nil {
			return nil, nil, err
		}
		for _, slug := range changed {
			seen[slug] = true
		}
		if slices.Contains(claimed, ledger.File()) {
			ledgerCommits = append(ledgerCommits, sha)
		}
	}
	for slug := range seen {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	if len(slugs) == 0 {
		return nil, nil, nil
	}

	headRuns, err := ledgerRunsAt(repo, ledger, head)
	if err != nil {
		return nil, nil, fmt.Errorf("%s at %s: %w", ledger.File(), head, err)
	}
	created = map[string]string{}
	// A run the local commits created and then removed is stamped only by a commit that held it.
	// Without a stamp it would match any older run of its slug.
	var gone []string
	for _, slug := range slugs {
		index := slices.IndexFunc(headRuns, func(run fabriclayout.LedgerRun) bool { return run.Slug == slug })
		switch {
		case index < 0:
			gone = append(gone, slug)
		case !headRuns[index].Created.IsZero():
			created[slug] = headRuns[index].Created.UTC().Format(time.RFC3339)
		}
	}
	unstamped := func(slug string) bool { _, stamped := created[slug]; return !stamped }
	for _, sha := range ledgerCommits {
		if !slices.ContainsFunc(gone, unstamped) {
			break
		}
		if err := addLedgerCreatedStamps(repo, ledger, sha, created, false, func(slug string) bool { return slices.Contains(gone, slug) }); err != nil {
			return nil, nil, err
		}
	}
	return slugs, created, nil
}

// hubLocationOfBolt resolves the location of the hub prime worktree whose Bolt checkout is boltDir.
func hubLocationOfBolt(boltDir string) (*lymcwd.Location, error) {
	entries, err := List(boltDir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.Main {
			continue
		}
		slug, ok := fabriclayout.WeftWarpSlug(filepath.Base(filepath.Clean(filepath.FromSlash(entry.Path))))
		if !ok {
			return nil, fmt.Errorf("the main worktree %s of the records repository is no weft sibling", entry.Path)
		}
		return lymcwd.ResolveWorktree(filepath.Join(filepath.Dir(boltDir), slug))
	}
	return nil, fmt.Errorf("the records repository of %s lists no main worktree", boltDir)
}

// replayBolt brings the Bolt checkout level with upstream when both moved, under its caller's locks.
// A conflict returns ErrReplayConflict with the starting tip restored.
// With a by-entry commit and no run ledger registered, it returns ErrReplayerMissing before the branch moves.
// A failed restore is joined into the returned error.
func replayBolt(rec *Mutations, l *lymcwd.Location, boltDir, upstream string, ended EndedSet) (ReplayOutcome, error) {
	_, outcome, err := runReplay(rec, l, fabriccore.ReplayFacts{Store: fabriccore.StoreBolt, Dir: boltDir, Upstream: upstream, Ended: ended})
	return outcome, err
}

// runReplay runs the replay flow over a checkout, on the facts its caller hands it:
// Store, Dir, Upstream and Ended, with Base and Tip where the replay takes them.
// Its caller holds the locks of the checkout.
func runReplay(rec *Mutations, l *lymcwd.Location, handed fabriccore.ReplayFacts) (fabriccore.Snapshot, ReplayOutcome, error) {
	// The ledger's name is empty with none registered; a commit that needs the ledger then refuses at its read.
	_, handed.LedgerName, _ = runLedger()
	read := &replayRead{rec: rec, l: l, dir: handed.Dir, facts: handed, narrowed: fabriccore.NarrowedSlugs(handed.Ended)}
	reader := read.reader()
	snapshot, err := runRule(fabriccore.ReplayRule, fabriccore.ReplayRule(fabriccore.Snapshot{}), reader, nil, newRunEnv(nil, l, rec, reader), nil)
	if err != nil {
		return snapshot, ReplayOutcome{}, err
	}

	result := fabriccore.ReplayVerdict(snapshot)
	// Only the restore and the release of the starting tip run after the first failure, and their failures are joined in.
	var stopErr, restoreErr error
	for _, outcome := range snapshot.Outcomes {
		switch {
		case outcome.Err == nil:
		case outcome.Action.Kind == fabriccore.ActionReplayRestore, outcome.Action.Kind == fabriccore.ActionReplayRelease:
			restoreErr = errors.Join(restoreErr, outcome.Err)
		case stopErr == nil:
			stopErr = outcome.Err
		}
	}
	cause := result.ReadErr
	if cause == nil {
		cause = stopErr
	}
	if restoreErr != nil {
		cause = errors.Join(cause, restoreErr)
	}
	if cause == nil && handed.Store == fabriccore.StoreBolt && result.Moved {
		rec.Append(fabriclayout.KindRepoAdvanced, handed.Dir, read.facts.End)
	}
	return snapshot, result, cause
}

// replayRead is the read state of one replay: where it reads and what it has read.
type replayRead struct {
	// rec records the seed commits the replay dropped.
	rec   *Mutations
	l     *lymcwd.Location
	dir   string
	facts fabriccore.ReplayFacts
	// narrowed are the ended runs whose Finalize state is read, in slug order.
	narrowed []string
	// pairLocation is the pair of the run whose status was read last.
	pairLocation *lymcwd.Location
}

// reader returns the reader of the replay's fields.
func (s *replayRead) reader() *snapshotReader {
	reader := newSnapshotReader("", nil)
	reader.field(fabriccore.FieldReplayAhead, func(*fabriccore.Snapshot) error { return s.readAhead(reader) })
	// The three finalize fields are cursors, since the walk over the ended runs asks each of them once per run.
	reader.cursorField(fabriccore.FieldFinalizePair, func(*fabriccore.Snapshot) error {
		s.readFinalizePair()
		return nil
	})
	reader.cursorField(fabriccore.FieldFinalizeParent, func(*fabriccore.Snapshot) error {
		s.readFinalizeParent(reader)
		return nil
	})
	reader.cursorField(fabriccore.FieldFinalizePrime, func(*fabriccore.Snapshot) error {
		s.readFinalizePrime()
		return nil
	})
	reader.field(fabriccore.FieldReplayCommits, func(*fabriccore.Snapshot) error { return s.readCommits(reader) })
	reader.field(fabriccore.FieldReplayBaseline, func(*fabriccore.Snapshot) error {
		s.readBaseline(reader)
		return nil
	})
	reader.field(fabriccore.FieldReplayEnd, func(*fabriccore.Snapshot) error {
		s.readEnd(reader)
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Replay = s.facts })
	return reader
}

// readAhead reads upstream's commit, the starting tip and the local commits,
// with the commit they are counted from where the replay needs it.
func (s *replayRead) readAhead(reader *snapshotReader) error {
	repo := reader.repo(s.dir)
	upstreamSHA, err := repo.ResolveSHA(s.facts.Upstream)
	if err != nil {
		return err
	}
	// A handed base counts the commits past it, and stands in for the merge base.
	if s.facts.Base != "" || s.facts.Tip != "" {
		start, err := reader.headCommit(s.dir)
		if err != nil {
			return err
		}
		ahead, err := repo.CommitsNotIn(cmp.Or(s.facts.Tip, start), cmp.Or(s.facts.Base, upstreamSHA))
		if err != nil {
			return err
		}
		slices.Reverse(ahead)
		s.facts.AheadRead, s.facts.UpstreamSHA, s.facts.Start, s.facts.Ahead, s.facts.MergeBase = true, upstreamSHA, start, ahead, s.facts.Base
		return nil
	}
	start, ahead, err := replayAhead(reader, s.dir, upstreamSHA)
	if err != nil {
		return err
	}
	if s.facts.Store == fabriccore.StoreBolt && len(ahead) > 0 {
		if s.facts.MergeBase, err = repo.MergeBase(start, upstreamSHA); err != nil {
			return err
		}
	}
	s.facts.AheadRead, s.facts.UpstreamSHA, s.facts.Start, s.facts.Ahead = true, upstreamSHA, start, ahead
	return nil
}

// readFinalizePair reads the status, in its own pair, of the next ended run whose Finalize state is read.
// A failure is logged and kept in the facts.
func (s *replayRead) readFinalizePair() {
	check := fabriccore.ReplayFinalizeCheck{Slug: s.narrowed[len(s.facts.Narrowed)]}
	var err error
	s.pairLocation, check.PairRows, check.PairFound, err = pairFinalizeRows(s.l, check.Slug)
	if err != nil {
		warnFinalizeUnread(check.Slug, err)
		check.Failed = true
	}
	s.facts.Narrowed = append(s.facts.Narrowed, check)
}

// readFinalizeParent reads whether the parent branch holds the task work of the run whose status was read last.
// A failure is logged and kept in the facts.
func (s *replayRead) readFinalizeParent(reader *snapshotReader) {
	check := &s.facts.Narrowed[len(s.facts.Narrowed)-1]
	holds, err := parentHoldsTaskWorkAt(reader, s.l, s.pairLocation, check.Slug, localParentRefPrefix)
	if err != nil {
		warnFinalizeUnread(check.Slug, err)
		check.Failed = true
	}
	check.ParentRead, check.ParentHolds = true, holds
}

// readFinalizePrime reads the status, in the prime worktree, of the run whose status was read last.
// A failure is logged and kept in the facts.
func (s *replayRead) readFinalizePrime() {
	check := &s.facts.Narrowed[len(s.facts.Narrowed)-1]
	rows, found, err := primeFinalizeRows(s.l, check.Slug)
	if err != nil {
		warnFinalizeUnread(check.Slug, err)
		check.Failed = true
	}
	check.PrimeRead, check.PrimeFound, check.PrimeRows = true, found, rows
}

// readCommits reads each commit's detail and what its classification needs.
// The run ledger is needed only for a commit whose every path a replayer claims.
func (s *replayRead) readCommits(reader *snapshotReader) error {
	repo := reader.repo(s.dir)
	live := fabriccore.ClassifyReplay(s.facts).Live
	for _, slug := range s.narrowed {
		if _, stays := live[slug]; !stays {
			logLeftToLanding(slug)
		}
	}
	var ledger RunLedger
	for _, sha := range s.facts.Ahead {
		detail, err := repo.CommitDetail(sha)
		if err != nil {
			return err
		}
		commit := fabriccore.ReplayCommit{SHA: sha, Message: detail.Message, Paths: detail.Paths}
		if s.facts.Store == fabriccore.StoreBolt && !fabriccore.IsSeedCommit(detail.Message, detail.Paths) {
			commit.Claimants = map[string]string{}
			for _, path := range detail.Paths {
				if replayer, claimed := claimantOf(path); claimed {
					commit.Claimants[path] = replayer.Name()
				}
			}
			if len(detail.Paths) > 0 && len(commit.Claimants) == len(detail.Paths) {
				if ledger == nil {
					if ledger, s.facts.LedgerName, err = runLedger(); err != nil {
						return err
					}
				}
				if commit.Parent, err = firstParent(repo, sha); err != nil {
					return err
				}
				if commit.Runs, err = commitLedgerRuns(repo, ledger, sha, commit.Parent, detail.Paths); err != nil {
					return err
				}
			}
		}
		s.facts.Commits = append(s.facts.Commits, commit)
	}
	if s.facts.Store == fabriccore.StoreRecords {
		s.facts.RunDirs = map[string]string{}
		for slug := range live {
			s.facts.RunDirs[slug] = runDirInRecords(s.l, slug)
		}
	}
	s.facts.CommitsRead = true
	return nil
}

// readBaseline reads the tip after the picks and the files the worktree already holds changed.
// A failure is only kept in the facts.
func (s *replayRead) readBaseline(reader *snapshotReader) {
	s.facts.BaselineRead = true
	s.facts.AfterPicks, s.facts.BaselineErr = reader.headCommit(s.dir)
	if s.facts.BaselineErr == nil {
		s.facts.Baseline, s.facts.BaselineErr = reader.repo(s.dir).WorktreeChangedFiles()
	}
}

// readEnd records the dropped seed commits and reads the tip the replay ended on.
// A failure is only kept in the facts.
func (s *replayRead) readEnd(reader *snapshotReader) {
	if seed := fabriccore.ClassifyReplay(s.facts).Seed; len(seed) > 0 {
		s.rec.Append(fabriclayout.KindCommitsDropped, s.dir, strings.Join(seed, " "))
	}
	s.facts.EndRead = true
	s.facts.End, s.facts.EndErr = reader.headCommit(s.dir)
}

// runByEntryApply applies the action's commit SHA by entry onto the checkout at Path.
// Each replayer that claims one of Paths applies its own files, read at Base, Before and SHA.
// It produces what each replayer answered, those that ran before a failure included.
func runByEntryApply(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	repo := env.reader.repo(action.Path)
	// replayerFiles is one replayer and the files it applies.
	type replayerFiles struct {
		replayer BoltReplayer
		files    []fabriclayout.ReplayFile
	}
	var groups []*replayerFiles
	for _, path := range action.Paths {
		replayer, _ := claimantOf(path)
		file := fabriclayout.ReplayFile{Path: path}
		var err error
		if file.Base, err = blobAt(repo, action.Base, path); err != nil {
			return fabriccore.Produced{}, err
		}
		if file.Before, err = blobAt(repo, action.Before, path); err != nil {
			return fabriccore.Produced{}, err
		}
		if file.After, err = blobAt(repo, action.SHA, path); err != nil {
			return fabriccore.Produced{}, err
		}
		index := slices.IndexFunc(groups, func(group *replayerFiles) bool { return group.replayer.Name() == replayer.Name() })
		if index < 0 {
			groups = append(groups, &replayerFiles{replayer: replayer})
			index = len(groups) - 1
		}
		groups[index].files = append(groups[index].files, file)
	}

	var produced fabriccore.Produced
	for _, group := range groups {
		result, err := group.replayer.Apply(fabriclayout.ReplayRequest{Dir: action.Path, Files: group.files})
		if err != nil {
			return produced, fmt.Errorf("replay Bolt commit %s by entry with %s: %w", action.SHA, group.replayer.Name(), err)
		}
		produced.Applied = append(produced.Applied, fabriccore.ReplayApplied{
			Replayer: group.replayer.Name(), Lost: result.Lost, Refused: result.Refused, Empty: result.Empty,
		})
	}
	return produced, nil
}

// runByEntryCommit commits in the checkout at the action's Path what the replayers kept of the commit SHA.
// It leaves out Paths, the files the checkout held changed before the replay.
func runByEntryCommit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	repo := env.reader.repo(action.Path)
	changed, err := repo.WorktreeChangedFiles()
	if err != nil {
		return fabriccore.Produced{}, err
	}
	changed = slices.DeleteFunc(changed, func(path string) bool { return slices.Contains(action.Paths, path) })
	if _, _, err := repo.StageAndCommit(action.Message, changed); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("commit the replay of Bolt commit %s: %w", action.SHA, err)
	}
	return fabriccore.Produced{}, nil
}
