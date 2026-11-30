// replay.go holds the records replay, which brings a records branch level with a moved origin.
// It drives the replay's flow, with the reads and the actions that flow asks for,
// and it reads which runs origin has ended and which of those this machine's own landing has reached.
// A weft worktree is replayed commit by commit;
// the Bolt checkout is replayed by entry through the registered Bolt replayers.

package fabricengine

import (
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
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// EndedHandedOver marks, in the EndedSet a prime's records replay reads, a run this machine handed over to another.
// Its commits go under local set-aside tags like an ended run's, and the other runs' commits replay in order.
const EndedHandedOver = fabriccore.EndedHandedOver

// setAsideTagPrefix is the short-name prefix of the local tag that keeps a commit a replay set aside.
// No archive reader matches it.
const setAsideTagPrefix = "set-aside/"

// ErrReplayConflict is returned by a records replay that stopped on a commit it could not apply.
// The error wraps the conflicting paths, and the starting tip is restored.
var ErrReplayConflict error = errors.New("records replay stopped on a conflict")

// ErrReplayDirty is returned by a records replay that refused over an uncommitted tracked change.
// The change lies on a path the replay would touch, and the error wraps those paths with the branch unmoved.
var ErrReplayDirty error = errors.New("records replay refused over an uncommitted change")

// replayConflict is the error for a pick that does not apply cleanly.
// It carries the commit, the conflicting paths and the cause, and errors.Is reports it as a replay conflict.
type replayConflict struct {
	commit string
	paths  []string
	cause  error
}

func (e *replayConflict) Error() string {
	return fmt.Sprintf("%s: commit %s conflicts on %s", ErrReplayConflict, e.commit, joinOrNone(e.paths))
}

func (e *replayConflict) Is(target error) bool { return target == ErrReplayConflict }

func (e *replayConflict) Unwrap() error { return e.cause }

// EndedSet maps the slug of each run origin has ended to how it ended.
// "done" marks a run the ledger holds as ended, a pruned one included whose last held state was ended.
// "removed" marks a run pruned or deleted before it ended.
type EndedSet map[string]string

// SetAsideCommit is a local commit a replay did not re-apply, kept under a local tag.
type SetAsideCommit struct {
	Commit string
	Slug   string
	Tag    string
}

// ReplayOutcome reports what a records replay did with the local commits origin lacked.
// Replayed holds the commits re-applied.
// Dropped holds those that became empty or were seed commits.
// SetAside holds those kept only under a tag.
// Conflicts names the paths a stop conflicted on.
// Lost and Refused hold the changes a by-entry replay did not apply.
type ReplayOutcome struct {
	Replayed  []string
	Dropped   []string
	SetAside  []SetAsideCommit
	Conflicts []string
	Lost      []fabriclayout.ReplayFinding
	Refused   []fabriclayout.ReplayFinding
}

// ledgerRunsAt reads the runs the ledger's file holds at rev, none when the file is absent there.
func ledgerRunsAt(repo *gitrepo.Repo, ledger RunLedger, rev string) ([]fabriclayout.LedgerRun, error) {
	data, err := blobAt(repo, rev, ledger.File())
	if err != nil {
		return nil, err
	}
	return ledger.Runs(data)
}

// readEndedSet reads which of slugs origin has ended.
// It reads the records repository at recordsRoot and its ref boltRef.
// The ref holds origin's Bolt tip as last fetched.
// A slug is ended when the run ledger marks its run ended on that tip.
// A pruned run is one absent from the tip and present in a commit of its history.
// It is ended as done when the newest commit holding it marks it ended, and as removed otherwise.
// With a created stamp in localCreated for the slug, the run on the tip or in the history must carry the same stamp,
// so a pruned slug reused by a run only the local ledger holds is never ended.
// A slug only the local ledger ever held matches nothing.
// It runs no network call and reads the ledger's file through the registered run ledger.
// It returns ErrReplayerMissing when no run ledger is registered.
func readEndedSet(recordsRoot, boltRef string, slugs []string, localCreated map[string]string) (EndedSet, error) {
	ledger, _, err := runLedger()
	if err != nil {
		return nil, err
	}
	repo := gitrepo.New(recordsRoot)
	tip, err := repo.ResolveSHA(boltRef)
	if err != nil {
		return nil, fmt.Errorf("read the ended set: %w", err)
	}
	facts := fabriccore.EndedSetFacts{Slugs: slugs, Created: localCreated, Tip: tip}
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

// readEndedStep reads into facts the one ledger read that deciding the ended set asked for as read.
// A first read of the history lists its commits, and each later one reads the runs of the next of them.
func readEndedStep(repo *gitrepo.Repo, ledger RunLedger, read fabriccore.Field, facts *fabriccore.EndedSetFacts) error {
	switch {
	case read == fabriccore.FieldEndedTip:
		runs, err := ledgerRunsAt(repo, ledger, facts.Tip)
		if err != nil {
			return fmt.Errorf("read the ended set: %s at %s: %w", ledger.File(), facts.Tip, err)
		}
		facts.TipRuns, facts.TipRead = runs, true
	case !facts.HistoryRead:
		history, err := repo.Log(facts.Tip, gitrepo.LogQuery{PathPrefix: ledger.File()})
		if err != nil {
			return fmt.Errorf("read the ended set: history of %s at %s: %w", ledger.File(), facts.Tip, err)
		}
		for _, commit := range history {
			facts.History = append(facts.History, commit.SHA)
		}
		facts.HistoryRead = true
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

// finalizeEntered reports whether local state shows slug's run past the parent-side merge of its Finalize.
// That merge writes the done mark, and its landing reaches origin.
// It reads the pair's loom status, the pair's local parent branch and the prime's batten status of the slug.
// The run counts as entered when one of these holds:
// the loom status has a Finalize history row;
// the current producer is Finalize and the local parent branch already holds the task's work;
// the batten status is at Land, a later row, or done.
// A current producer Finalize alone never counts, since it reads Finalize at every Finalize entry, before the merge.
// A pair status at Raddle-File counts too when how is fabriccore.EndedDone.
// A raddle run has no Finalize, and that row ends the run's own entry,
// so an entry origin shows done is the run's own finish, with Land and Worktree-Teardown still to come.
// An entry origin removed from its board before it ended done is a real end,
// so it reconciles as ended at Raddle-File.
// A Raddle-File history row alone never counts, since a return sends the run back to Raddle-Write.
// A read failure counts as entered, logged at Warn, so a doubt never sets aside this machine's own landing.
func finalizeEntered(l *lymcwd.Location, slug, how string) bool {
	entered, err := finalizeEnteredRead(l, slug, how)
	if err != nil {
		warnFinalizeUnread(slug, err)
		return true
	}
	return entered
}

// warnFinalizeUnread logs that slug's Finalize state could not be read.
func warnFinalizeUnread(slug string, err error) {
	logger.Warn("fabricengine: the run's Finalize state could not be read, so its landing counts as entered", "slug", slug, "error", err)
}

// logLeftToLanding logs that slug stays out of the ended set because this machine's own landing has reached it.
func logLeftToLanding(slug string) {
	logger.Info("fabricengine: a run origin has ended is left to this machine's own landing", "slug", slug)
}

func finalizeEnteredRead(l *lymcwd.Location, slug, how string) (bool, error) {
	pairLocation, rows, found, err := pairFinalizeRows(l, slug)
	if err != nil {
		return false, err
	}
	if found {
		entered, askParent := fabriccore.FinalizeEnteredByPair(how, rows)
		if askParent {
			if entered, err = parentHoldsTaskWork(l, pairLocation, slug); err != nil {
				return false, err
			}
		}
		if entered {
			return true, nil
		}
	}
	rows, found, err = primeFinalizeRows(l, slug)
	if err != nil {
		return false, err
	}
	return found && fabriccore.FinalizeEnteredByPrime(rows), nil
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

// pairFinalizeRows reads the status of slug's run in its own pair.
// It reports false, with no location, when no pair stands.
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

// primeFinalizeRows reads the status the prime holds of slug's run, and reports false when it holds none.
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

// The ref prefixes a branch is read under: the local branch, and origin's remote-tracking branch.
const (
	localParentRefPrefix = "refs/heads/"
	originRefPrefix      = "refs/remotes/" + originRemoteName + "/"
)

// parentHoldsTaskWork reports whether the pair's local parent branch already holds the work of the pair's task branch.
func parentHoldsTaskWork(l, pairLocation *lymcwd.Location, slug string) (bool, error) {
	return parentHoldsTaskWorkAt(l, pairLocation, slug, localParentRefPrefix)
}

// parentHoldsTaskWorkAt reports whether the pair's parent branch holds the work of the pair's task branch.
// A pair with a detach marker is judged at the marker's branch, never at its HEAD.
// The parent branch is read under refPrefix.
// A parent branch with no ref under originRefPrefix reads false.
func parentHoldsTaskWorkAt(l, pairLocation *lymcwd.Location, slug, refPrefix string) (bool, error) {
	origin, found, err := ReadOriginFor(l, slug)
	if err != nil {
		return false, err
	}
	if !found {
		return false, fmt.Errorf("the pair %s has no origin record naming its parent branch", slug)
	}
	pair, err := Open(pairLocation)
	if err != nil {
		return false, err
	}
	marked, stands, err := ReadDetachMarker(pairLocation)
	if err != nil {
		return false, err
	}
	var taskHead string
	if stands {
		taskHead, err = markedBranchTip(pairLocation, marked)
	} else {
		taskHead, err = pair.code.CurrentSHA()
	}
	if err != nil {
		return false, err
	}
	parentRef := refPrefix + origin.ParentBranch
	if refPrefix == originRefPrefix {
		if _, err := pair.code.RefSHA(parentRef); errors.Is(err, gitrepo.ErrRefNotFound) {
			return false, nil
		} else if err != nil {
			return false, err
		}
	}
	return pair.HoldsWork(parentRef, taskHead)
}

// ParentHoldsTaskWork reports whether the pair's local parent branch already holds the work of the pair's task branch.
// That marks a Finalize already past its parent-side merge.
// It returns an error when the pair has no origin record naming its parent branch or a branch cannot be read.
func ParentHoldsTaskWork(l, pairLocation *lymcwd.Location, slug string) (bool, error) {
	return parentHoldsTaskWork(l, pairLocation, slug)
}

// withoutFinalizeEntered returns the part of ended whose slugs this machine's own landing has not reached,
// so a replay never sets aside the commits of a run this machine landed.
// A run marked EndedHandedOver stays, since its commits are never replayed here.
// A set holding any other run needs the run-records paths and the status codec.
// A process lacking either is refused before any run is read.
func withoutFinalizeEntered(l *lymcwd.Location, ended EndedSet) (EndedSet, error) {
	checked := false
	for _, how := range ended {
		checked = checked || how != EndedHandedOver
	}
	if !checked {
		return ended, nil
	}
	if err := refuseUnsuppliedSeams(fabriccore.SeamRunRecordPaths, fabriccore.SeamStatusCodec); err != nil {
		return nil, err
	}
	live := EndedSet{}
	for slug, how := range ended {
		if how != EndedHandedOver && finalizeEntered(l, slug, how) {
			logLeftToLanding(slug)
			continue
		}
		live[slug] = how
	}
	return live, nil
}

// sortedSlugs returns the slugs of ended in order.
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

// replayAhead returns the commits repo holds over upstream, oldest first, and repo's current tip.
// It returns no commit when upstream holds nothing repo lacks, since there is nothing to replay then.
func replayAhead(repo *gitrepo.Repo, upstream string) (tip string, ahead []string, err error) {
	tip, err = repo.CurrentSHA()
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
// The request refuses a tracked change on any of touched.
func replayRequest(target string, ownership pathOwnership, touched []string) pathRequest {
	slices.Sort(touched)
	return pathRequest{
		what:      "replay local commits onto origin",
		container: filepath.Dir(target),
		target:    target,
		ownership: ownership,
		dirtiness: dirtyTrackedOn(slices.Compact(touched)),
		force:     false,
	}
}

// replayWeft brings a weft worktree's branch level with upstream when both moved, under its caller's locks.
// It refuses with ErrReplayDirty, naming the paths, when a tracked change sits on a path the local commits touch,
// and it leaves the branch unmoved.
// A local commit that origin lacks is kept under a local set-aside tag instead of replayed.
// That happens only when every path of the commit lies under an ended run's record directory.
// The tags are made before the branch moves, so a stop leaves a tag on a commit still on the branch.
// The other commits are replayed onto upstream oldest first, and a commit that becomes empty is dropped.
// A conflict returns ErrReplayConflict with the starting tip restored.
// The ended set is first narrowed to the runs this machine's own landing has not reached.
func replayWeft(rec *Mutations, l *lymcwd.Location, worktree, upstream string, ended EndedSet) (ReplayOutcome, error) {
	_, outcome, err := runReplay(rec, l, worktree, upstream, ended, fabriccore.StoreRecords)
	return outcome, err
}

// setAsideTag puts the local tag `set-aside/<slug>/<short sha>` on sha, and returns its name.
// The tag prefix is one no archive reader matches, so a set-aside commit shows as no run.
// A tag already on sha is kept.
// An empty slug is a set-aside of the run ledger, which has no run to name.
// The tag then takes `replayer/<ledger name>` in the slug's place.
// It appends KindTagCreated once the tag exists.
// Its target is the repository root and its detail is the tag name.
func setAsideTag(rec *Mutations, repo *gitrepo.Repo, slug, sha string) (string, error) {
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
	existing, err := gitexec.Run([]string{"for-each-ref", "--format=%(objectname)", "refs/tags/" + tag}, commonDir)
	if err != nil {
		return "", fmt.Errorf("look up set-aside tag %q: %w", tag, err)
	}
	switch existing = strings.TrimSpace(existing); {
	case existing == "":
		if _, err := gitexec.Run([]string{"tag", tag, sha}, commonDir); err != nil {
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

// firstParent returns the first parent of sha, empty for a root commit.
func firstParent(repo *gitrepo.Repo, sha string) (string, error) {
	parents, err := repo.CommitParents(sha)
	if err != nil || len(parents) == 0 {
		return "", err
	}
	return parents[0], nil
}

// commitLedgerRuns returns the slugs of the runs a commit of paths touches, as the run ledger judges them.
// The ledger sees its file as the commit's parent and the commit hold it, and nil for both when paths leaves the file alone.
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

// localLedgerRuns returns the sorted slugs of the runs the local commits ahead change, and the created stamps at head.
// A slug absent at head carries no stamp.
// With no run ledger registered, a commit that touches no path a registered replayer claims changes no run.
// A commit that touches such a path returns ErrReplayerMissing.
func localLedgerRuns(repo *gitrepo.Repo, head string, ahead []string) (slugs []string, created map[string]string, err error) {
	ledger, _, ledgerErr := runLedger()
	seen := map[string]bool{}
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
	}
	for slug := range seen {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	if len(slugs) == 0 {
		return nil, nil, nil
	}

	runs, err := ledgerRunsAt(repo, ledger, head)
	if err != nil {
		return nil, nil, fmt.Errorf("%s at %s: %w", ledger.File(), head, err)
	}
	created = map[string]string{}
	for _, run := range runs {
		if seen[run.Slug] && !run.Created.IsZero() {
			created[run.Slug] = run.Created.UTC().Format(time.RFC3339)
		}
	}
	return slugs, created, nil
}

// hubLocationOfBolt resolves the location of the hub prime worktree whose Bolt checkout is boltDir.
// The prime is the warp slug of the records repository's main worktree.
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
// A seed commit is dropped.
// A commit whose every path a registered replayer claims is re-applied by entry onto upstream;
// the claiming replayers apply it, so a file only one side changed never conflicts,
// and no entry change stops the replay.
// A by-entry commit is set aside under a tag when every run the run ledger says it touches is ended.
// If it also touches a path another replayer claims, only the ledger's part is skipped;
// its original is tagged, and the other replayers still apply theirs.
// A commit that lost a value or met a refusal is committed for what was kept,
// and its original is kept under a set-aside tag.
// Any other commit is replayed by cherry-pick;
// its conflict returns ErrReplayConflict with the starting tip restored.
// The run ledger is read only once some commit is by-entry;
// when none is registered, it returns ErrReplayerMissing before the branch moves.
// Every set-aside commit is tagged before the branch moves or as its replay reports it.
// A later failure restores the starting tip;
// a restore git refuses, as over a file the failed replay had already written, is joined into the returned error.
// The ended set is first narrowed to the runs this machine's own landing has not reached.
func replayBolt(rec *Mutations, l *lymcwd.Location, boltDir, upstream string, ended EndedSet) (ReplayOutcome, error) {
	_, outcome, err := runReplay(rec, l, boltDir, upstream, ended, fabriccore.StoreBolt)
	return outcome, err
}

// runReplay runs the replay flow over the checkout at dir, which store names as a records worktree or the board.
// It returns the snapshot the flow ended on beside what it did.
// Its caller holds the locks of the checkout.
func runReplay(rec *Mutations, l *lymcwd.Location, dir, upstream string, ended EndedSet, store fabriccore.Store) (fabriccore.Snapshot, ReplayOutcome, error) {
	// The ledger's name is empty with none registered; a commit that needs the ledger then refuses at its read.
	_, ledgerName, _ := runLedger()
	run := &replaySteps{
		rec:  rec,
		l:    l,
		dir:  dir,
		repo: gitrepo.New(dir),
		facts: fabriccore.ReplayFacts{
			Store: store, Upstream: upstream, Ended: map[string]string(ended), LedgerName: ledgerName,
			Tags: map[string]string{}, Applied: map[string][]fabriccore.ReplayApplied{},
		},
		narrowed: slices.DeleteFunc(sortedSlugs(ended), func(slug string) bool { return ended[slug] == EndedHandedOver }),
	}
	snapshot, err := runRule(fabriccore.ReplayRule, fabriccore.ReplayRule(fabriccore.Snapshot{}), run.read, nil, run.runners(), nil)
	if err != nil {
		return snapshot, ReplayOutcome{}, err
	}

	result := fabriccore.ReplayVerdict(snapshot)
	outcome := ReplayOutcome{
		Replayed: result.Replayed, Dropped: result.Dropped, Conflicts: result.Conflicts,
		Lost: result.Lost, Refused: result.Refused,
	}
	for _, aside := range result.SetAside {
		outcome.SetAside = append(outcome.SetAside, SetAsideCommit{Commit: aside.Commit, Slug: aside.Slug, Tag: aside.Tag})
	}
	var cause error
	switch {
	case result.ReadErr != nil:
		cause = result.ReadErr
	case result.Stop != "":
		cause = run.cause
	}
	if run.restoreErr != nil {
		cause = errors.Join(cause, run.restoreErr)
	}
	if cause == nil && store == fabriccore.StoreBolt && result.Moved {
		rec.Append(fabriclayout.KindRepoAdvanced, dir, run.facts.End)
	}
	return snapshot, outcome, cause
}

// replaySteps is one run of the replay flow.
type replaySteps struct {
	rec   *Mutations
	l     *lymcwd.Location
	dir   string
	repo  *gitrepo.Repo
	facts fabriccore.ReplayFacts
	// narrowed are the ended runs whose Finalize state is read, in slug order.
	narrowed []string
	// pairLocation is the pair of the run whose status was read last.
	pairLocation *lymcwd.Location
	// cause is the error of the action that stopped the flow, and restoreErr that of a refused restore.
	cause      error
	restoreErr error
}

// read fills the snapshot.
func (s *replaySteps) read(_ fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	for _, field := range fields {
		var err error
		switch field {
		case fabriccore.FieldReplayAhead:
			err = s.readAhead()
		case fabriccore.FieldSeams:
			snapshot.Seams = suppliedSeams()
		case fabriccore.FieldFinalizePair:
			s.readFinalizePair()
		case fabriccore.FieldFinalizeParent:
			s.readFinalizeParent()
		case fabriccore.FieldFinalizePrime:
			s.readFinalizePrime()
		case fabriccore.FieldReplayCommits:
			err = s.readCommits()
		case fabriccore.FieldReplayBaseline:
			s.readBaseline()
		case fabriccore.FieldReplayEnd:
			s.readEnd()
		}
		if err != nil {
			return err
		}
	}
	snapshot.Replay = s.facts
	return nil
}

// readAhead reads the upstream's commit and the commits the upstream lacks.
func (s *replaySteps) readAhead() error {
	upstreamSHA, err := s.repo.ResolveSHA(s.facts.Upstream)
	if err != nil {
		return err
	}
	start, ahead, err := replayAhead(s.repo, upstreamSHA)
	if err != nil {
		return err
	}
	if s.facts.Store == fabriccore.StoreBolt && len(ahead) > 0 {
		if s.facts.MergeBase, err = s.repo.MergeBase(start, upstreamSHA); err != nil {
			return err
		}
	}
	s.facts.AheadRead, s.facts.UpstreamSHA, s.facts.Start, s.facts.Ahead = true, upstreamSHA, start, ahead
	return nil
}

// readFinalizePair starts the check of the next ended run with the status its own pair holds.
func (s *replaySteps) readFinalizePair() {
	check := fabriccore.ReplayFinalizeCheck{Slug: s.narrowed[len(s.facts.Narrowed)]}
	var err error
	s.pairLocation, check.PairRows, check.PairFound, err = pairFinalizeRows(s.l, check.Slug)
	if err != nil {
		warnFinalizeUnread(check.Slug, err)
		check.Failed = true
	}
	s.facts.Narrowed = append(s.facts.Narrowed, check)
}

// readFinalizeParent reads whether the parent branch of the run checked last holds its task work.
func (s *replaySteps) readFinalizeParent() {
	check := &s.facts.Narrowed[len(s.facts.Narrowed)-1]
	holds, err := parentHoldsTaskWork(s.l, s.pairLocation, check.Slug)
	if err != nil {
		warnFinalizeUnread(check.Slug, err)
		check.Failed = true
	}
	check.ParentRead, check.ParentHolds = true, holds
}

// readFinalizePrime reads the status the prime holds of the run checked last.
func (s *replaySteps) readFinalizePrime() {
	check := &s.facts.Narrowed[len(s.facts.Narrowed)-1]
	rows, found, err := primeFinalizeRows(s.l, check.Slug)
	if err != nil {
		warnFinalizeUnread(check.Slug, err)
		check.Failed = true
	}
	check.PrimeRead, check.PrimeFound, check.PrimeRows = true, found, rows
}

// readCommits reads each commit's detail and what its classification needs.
// The run ledger is read only once a commit is found whose every path a replayer claims.
func (s *replaySteps) readCommits() error {
	live := fabriccore.ClassifyReplay(s.facts).Live
	for _, slug := range s.narrowed {
		if _, stays := live[slug]; !stays {
			logLeftToLanding(slug)
		}
	}
	var ledger RunLedger
	for _, sha := range s.facts.Ahead {
		detail, err := s.repo.CommitDetail(sha)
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
				if commit.Parent, err = firstParent(s.repo, sha); err != nil {
					return err
				}
				if commit.Runs, err = commitLedgerRuns(s.repo, ledger, sha, commit.Parent, detail.Paths); err != nil {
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
// A failure is kept for the rule, which restores the starting tip.
func (s *replaySteps) readBaseline() {
	s.facts.BaselineRead = true
	s.facts.AfterPicks, s.facts.BaselineErr = s.repo.CurrentSHA()
	if s.facts.BaselineErr == nil {
		s.facts.Baseline, s.facts.BaselineErr = s.repo.WorktreeChangedFiles()
	}
}

// readEnd records the dropped seed commits and reads the tip the replay ended on.
// A failure is kept for the rule, which restores the starting tip.
func (s *replaySteps) readEnd() {
	if seed := fabriccore.ClassifyReplay(s.facts).Seed; len(seed) > 0 {
		s.rec.Append(fabriclayout.KindCommitsDropped, s.dir, strings.Join(seed, " "))
	}
	s.facts.EndRead = true
	s.facts.End, s.facts.EndErr = s.repo.CurrentSHA()
}

// commit returns the read commit sha.
func (s *replaySteps) commit(sha string) fabriccore.ReplayCommit {
	return s.facts.Commits[slices.IndexFunc(s.facts.Commits, func(c fabriccore.ReplayCommit) bool { return c.SHA == sha })]
}

// runners returns the runners of the flow's actions, keeping the error of the one that stopped it.
func (s *replaySteps) runners() map[fabriccore.ActionKind]actionRunner {
	runners := map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionSetAsideTag: func(action fabriccore.Action) error {
			tag, err := setAsideTag(s.rec, s.repo, action.Ref, action.SHA)
			if err != nil {
				return err
			}
			s.facts.Tags[action.SHA] = tag
			return nil
		},
		fabriccore.ActionReplayPick:   s.pick,
		fabriccore.ActionByEntryApply: s.applyByEntry,
		fabriccore.ActionByEntryCommit: func(action fabriccore.Action) error {
			changed, err := s.repo.WorktreeChangedFiles()
			if err != nil {
				return err
			}
			changed = slices.DeleteFunc(changed, func(path string) bool { return slices.Contains(s.facts.Baseline, path) })
			if _, _, err := s.repo.StageAndCommit(action.Message, changed); err != nil {
				return fmt.Errorf("commit the replay of Bolt commit %s: %w", action.SHA, err)
			}
			return nil
		},
		fabriccore.ActionReplayRestore: func(action fabriccore.Action) error {
			return restoreReplayTip(s.rec, s.repo, action.SHA)
		},
	}
	for kind, run := range runners {
		runners[kind] = func(action fabriccore.Action) error {
			err := run(action)
			switch {
			case err == nil:
			case action.Kind == fabriccore.ActionReplayRestore:
				s.restoreErr = err
			default:
				s.cause = err
			}
			return err
		}
	}
	return runners
}

// pick resets onto the upstream and cherry-picks the picked commits.
// Every commit's paths count as touched, since the reset drops a set-aside commit too.
// A dirty file under a set-aside commit's path is therefore refused as well.
func (s *replaySteps) pick(action fabriccore.Action) error {
	var touched []string
	for _, commit := range s.facts.Commits {
		touched = append(touched, commit.Paths...)
	}
	ownership := ownedWarpCheckout(s.dir)
	if s.facts.Store == fabriccore.StoreBolt {
		ownership = ownedBoardWorktree()
	}
	dropped, err := cherryPickOnto(s.rec, replayRequest(s.dir, ownership, touched), s.repo, action.SHA, fabriccore.ClassifyReplay(s.facts).Picks)
	var conflict *replayConflict
	if errors.As(err, &conflict) {
		s.facts.Conflicts = conflict.paths
	}
	s.facts.PickDropped = dropped
	return err
}

// applyByEntry applies one commit by entry onto the checkout, each claiming replayer applying its own files.
// When every run the commit touches is live, the run ledger's own files are left out.
func (s *replaySteps) applyByEntry(action fabriccore.Action) error {
	_, ledgerName, err := runLedger()
	if err != nil {
		return err
	}
	commit := s.commit(action.SHA)
	skipLedger := fabriccore.RunsAllEnded(commit.Runs, fabriccore.ClassifyReplay(s.facts).Live)

	type replayerFiles struct {
		replayer BoltReplayer
		files    []fabriclayout.ReplayFile
	}
	var groups []*replayerFiles
	for _, path := range commit.Paths {
		replayer, _ := claimantOf(path)
		if skipLedger && replayer.Name() == ledgerName {
			continue
		}
		file := fabriclayout.ReplayFile{Path: path}
		if file.Base, err = blobAt(s.repo, s.facts.MergeBase, path); err != nil {
			return err
		}
		if file.Before, err = blobAt(s.repo, commit.Parent, path); err != nil {
			return err
		}
		if file.After, err = blobAt(s.repo, commit.SHA, path); err != nil {
			return err
		}
		index := slices.IndexFunc(groups, func(group *replayerFiles) bool { return group.replayer.Name() == replayer.Name() })
		if index < 0 {
			groups = append(groups, &replayerFiles{replayer: replayer})
			index = len(groups) - 1
		}
		groups[index].files = append(groups[index].files, file)
	}

	for _, group := range groups {
		result, err := group.replayer.Apply(fabriclayout.ReplayRequest{Dir: s.dir, Files: group.files})
		if err != nil {
			return fmt.Errorf("replay Bolt commit %s by entry with %s: %w", commit.SHA, group.replayer.Name(), err)
		}
		s.facts.Applied[commit.SHA] = append(s.facts.Applied[commit.SHA], fabriccore.ReplayApplied{
			Replayer: group.replayer.Name(), Lost: result.Lost, Refused: result.Refused, Empty: result.Empty,
		})
	}
	return nil
}
