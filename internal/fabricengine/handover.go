// handover.go holds the git steps of handing a run over to the machine of a takeover entry.
// Ending the run's processes and removing the local pair are not among them, since fabric owns neither.

package fabricengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/state"
)

// owedTipPushedHook is a test seam that runs after the owed code tip's push and before the records branch is read again.
var owedTipPushedHook func()

// HandOverRequest names what a hand-over covers.
type HandOverRequest struct {
	// Slug is the run handed over.
	Slug string
	// Pair is the run's task pair, nil for a run that has none here.
	Pair *lymcwd.Location
	// Parent is the parent pair the run's parent-side merge went into, nil when there is none.
	// It matters only together with Pair.
	Parent *lymcwd.Location
	// Entry is the takeover entry the hand-over answers.
	Entry fabriclayout.TakeoverEntry
	// DroppedIntents names the pause or cancel intents that never reached origin, for the notice.
	DroppedIntents []string
	// PrimeRecords is the prime whose records hold the run's unpushed transitions, nil when there is none to archive.
	// A set one has its local records tip pushed under an owner archive tag named for the run.
	PrimeRecords *lymcwd.Location
	// Notifier posts the hand-over notice; nil posts through the process's installed push notifier.
	Notifier PushNotifier
	// Context carries a network gate that goes ahead of the process's installed one; nil carries none.
	// The hand-over's pause admission and its remote calls go through it.
	// The end of the context also ends a remote git call that runs under it.
	Context context.Context
}

// HandOverResult reports what a hand-over did.
type HandOverResult struct {
	// Tags lists the owner archive tags it pushed.
	Tags []string
	// TipPushed reports whether it pushed the owed code tip and the tip stands on origin.
	// A tip the run gave up between the push and the re-read is taken off origin again and reports false.
	TipPushed bool
}

// HandOverTips hands the run req names over to the machine of req.Entry, under the slug's teardown lock.
// It pushes the owed code tip and archives the local tips origin lacks under owner archive tags.
// The tag of a tip that would publish a secret stays on this machine, and the notice names it.
// It resets a parent branch only the run's own merge put ahead of its upstream, and it posts one notice.
// The hand-over mark is written last, only once every earlier step succeeded and every tag it pushes landed.
// A failed archive wraps ErrArchiveFailed.
// It pushes no branch but the owed code tip, and no tag but the owner archive tags.
func HandOverTips(prime *lymcwd.Location, req HandOverRequest) (HandOverResult, error) {
	_, result, err := runHandOver(prime, req)
	return result, err
}

// handOverRead holds what one hand-over reads: the hub's path, the request and the facts read so far.
type handOverRead struct {
	hubPath string
	req     HandOverRequest
	// facts are copied into the snapshot after every read.
	facts fabriccore.HandOverFacts
	// originLags is whether origin's tip is held by the owed tip.
	originLags bool
}

// runHandOver runs the hand-over flow from the run's pair, or from the prime when the run has no pair here.
func runHandOver(prime *lymcwd.Location, req HandOverRequest) (fabriccore.Snapshot, HandOverResult, error) {
	read := &handOverRead{hubPath: prime.HubPath, req: req}
	read.facts = fabriccore.HandOverFacts{Slug: req.Slug, Machine: req.Entry.Machine, At: req.Entry.At, DroppedIntents: req.DroppedIntents}
	location := prime
	if req.Pair != nil {
		location = req.Pair
		read.facts.PairDir, read.facts.PairRecordsDir = req.Pair.WorktreePath(), RecordsWorktree(req.Pair)
	}
	if req.Parent != nil {
		read.facts.ParentDir = req.Parent.WorktreePath()
	}
	if req.PrimeRecords != nil {
		read.facts.PrimeRecordsDir = RecordsWorktree(req.PrimeRecords)
	}
	if req.Pair != nil {
		review, err := IsReviewPair(prime.HubPath, req.Slug)
		if err != nil {
			return fabriccore.Snapshot{}, HandOverResult{}, fmt.Errorf("%w: pair %s: %w", ErrArchiveFailed, req.Slug, err)
		}
		read.facts.Review = review
	}

	// Admitted before the rule takes the teardown lock, so a pause never holds the hand-over while it holds that lock.
	ctx := req.Context
	if ctx == nil {
		ctx = context.Background()
	}
	leaveGate, err := pauserecord.AdmitContext(ctx, pushLockGateOp)
	if err != nil {
		return fabriccore.Snapshot{}, HandOverResult{}, fmt.Errorf("fabricengine: hand over the run %q: %w", req.Slug, err)
	}
	defer leaveGate()

	reader := read.reader()
	reader.network = ctx
	env := newRunEnv(nil, location, NewMutations(prime.HubPath), reader)
	env.notifier = req.Notifier
	// Only the owed tip's own push runs the hook, never the move that gives the tip up again.
	env.refPushed = func(sha string) {
		if sha == read.facts.Owed.Tip && owedTipPushedHook != nil {
			owedTipPushedHook()
		}
	}
	snapshot, err := runRule(fabriccore.HandOverRule, fabriccore.HandOverRule(fabriccore.Snapshot{}), reader, read.lock, env, nil)
	verdict := fabriccore.HandOverVerdict(snapshot)
	result := HandOverResult{Tags: verdict.Tags, TipPushed: verdict.TipPushed}
	if failed, ok := fabriccore.LastFailure(snapshot); err == nil && ok {
		err = handOverError(verdict, failed.Err)
	}
	return snapshot, result, err
}

// runRefCreate creates the branch action.Ref at action.SHA on origin from the repository of action.Store.
func runRefCreate(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	dir, err := env.storeDir(action.Store)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	if err := env.reader.repo(dir).PushCommit(originRemoteName, action.SHA, action.Ref, gitrepo.RefNamespace{}); err != nil {
		return fabriccore.Produced{}, err
	}
	env.rec.AppendRef(fabriclayout.KindRemoteBranchUpdated, originRemoteName+"/"+action.Ref, action.SHA)
	if env.refPushed != nil {
		env.refPushed(action.SHA)
	}
	return fabriccore.Produced{}, nil
}

// runOwnerTag tags action.SHA as action.Ref in the repository at action.Path and pushes the tag to origin.
func runOwnerTag(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	repo := env.reader.repo(action.Path)
	if err := createTagAt(repo, action.Ref, action.SHA, action.Message); err != nil {
		return fabriccore.Produced{}, err
	}
	return fabriccore.Produced{}, pushArchiveTag(env.rec, env.reader, action.Path, action.Ref, nil)
}

// runNoticePost posts the notice through the run's notifier, else the installed one.
// The notice serves the operator, not correctness, so a failed post is logged and fails nothing.
func runNoticePost(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	notify := env.notifier
	if notify == nil {
		notify = installedNotifier()
	}
	if notify != nil {
		if _, err := notify(env.location.HubPath, fabriclayout.PushNotice{Line: action.Message, Topic: action.Ref}); err != nil {
			logger.Warn("fabricengine: the notice was not posted", "slug", action.Slug, "topic", action.Ref, "error", err)
		}
	}
	return fabriccore.Produced{}, nil
}

// runHandOverMarkWrite writes this machine's hand-over mark of the run action.Slug,
// naming the machine action.Ref and the takeover entry's time action.Message.
func runHandOverMarkWrite(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	mark := fabriclayout.HandOverMark{Machine: action.Ref, At: action.Message, Written: time.Now()}
	return fabriccore.Produced{}, WriteHandOverMark(env.location.HubPath, action.Slug, mark)
}

// handOverError returns the error a hand-over reports for actionErr, as verdict words it.
// A failed archive wraps ErrArchiveFailed.
func handOverError(verdict fabriccore.HandOverOutcome, actionErr error) error {
	switch {
	case verdict.ArchiveFailed:
		return fmt.Errorf("%w: %s: %w", ErrArchiveFailed, verdict.Stop, actionErr)
	case verdict.LostLeaseOnly:
		if errors.Is(actionErr, gitrepo.ErrLeaseRejected) {
			return errors.New(verdict.Stop + "; " + verdict.WayForward)
		}
		return actionErr
	case verdict.Stop == "":
		return actionErr
	case verdict.WayForward != "":
		return fmt.Errorf("%s: %w; %s", verdict.Stop, actionErr, verdict.WayForward)
	}
	return fmt.Errorf("%s: %w", verdict.Stop, actionErr)
}

// lock takes the run's teardown lock when phase is fabriccore.PhaseUnderLock and returns the function that releases it.
// In any other phase it takes nothing, and the returned function does nothing.
func (h *handOverRead) lock(phase fabriccore.Phase) (func(), error) {
	if phase != fabriccore.PhaseUnderLock {
		return func() {}, nil
	}
	if err := ensureTeardownLockDir(h.hubPath, h.req.Slug); err != nil {
		return nil, err
	}
	lockPath := fabriclayout.TeardownLockPath(h.hubPath, h.req.Slug)
	held, acquired, err := lock.AcquireWriteLockWithin(lockPath, fabriclayout.StatusPushLockWait)
	if err != nil {
		return nil, fmt.Errorf("take the teardown lock of the run %q: %w", h.req.Slug, err)
	}
	if !acquired {
		return nil, fmt.Errorf("a push or removal of the pair %q still holds its teardown lock (%s): %w", h.req.Slug, lock.HolderNote(lockPath), ErrPairPushRunning)
	}
	return func() { _ = held.Release() }, nil
}

// reader returns the reader of the hand-over's fields.
// The facts read before a failed read stay in the snapshot, so the result reports what was done.
func (h *handOverRead) reader() *snapshotReader {
	reader := newSnapshotReader(h.hubPath, nil)
	reader.field(fabriccore.FieldOwedTip, func(*fabriccore.Snapshot) error { return h.readOwedTip(reader) })
	reader.cursorField(fabriccore.FieldOwedTipAncestry, func(*fabriccore.Snapshot) error { return h.readOwedTipAncestry(reader) })
	reader.field(fabriccore.FieldOwedTipNamed, func(*fabriccore.Snapshot) error { return h.readOwedTipNamed(reader) })
	reader.cursorField(fabriccore.FieldParentAhead, func(*fabriccore.Snapshot) error {
		if err := h.readParentAhead(reader); err != nil {
			return fmt.Errorf("%w: parent of %s: %w", ErrArchiveFailed, h.req.Slug, err)
		}
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.HandOver = h.facts })
	return reader
}

// readOwedTip reads the code tip the run's last transition names and where origin stands to it.
func (h *handOverRead) readOwedTip(reader *snapshotReader) error {
	owed := &h.facts.Owed
	owed.Read = true
	upstream, hasUpstream, err := reader.upstream(h.facts.PairRecordsDir)
	if err != nil || !hasUpstream {
		return err
	}
	owed.HasUpstream = true
	owed.Tip, err = lastTransitionCodeTipOn(reader.repo(h.facts.PairRecordsDir), upstream, h.req.Slug)
	if err != nil || owed.Tip == "" {
		return err
	}
	codeDir := h.facts.PairDir
	owed.CodeBranch, err = reader.repo(codeDir).CurrentBranch()
	if err != nil {
		return fmt.Errorf("read the branch checked out at %s: %w", codeDir, err)
	}
	owed.OriginTip, err = remoteHeadTip(reader.repo(codeDir), codeDir, owed.CodeBranch)
	if err != nil || owed.OriginTip == owed.Tip {
		return err
	}
	owed.Held, err = holdsPublishableCommit(reader.repo(codeDir), codeDir, owed.Tip)
	return err
}

// readOwedTipAncestry fetches origin's tip and reads whether it holds the owed tip;
// the next call reads whether it lags.
// A diverged origin is logged, since the owed tip is then left to its archive tag.
func (h *handOverRead) readOwedTipAncestry(reader *snapshotReader) error {
	owed := &h.facts.Owed
	codeDir := h.facts.PairDir
	if !owed.HoldsRead {
		if _, err := reader.repo(codeDir).FetchWithArgs(originRemoteName, owed.OriginTip); err != nil {
			return fmt.Errorf("fetch the tip %s of branch %q from %q: %w", owed.OriginTip, owed.CodeBranch, originRemoteName, err)
		}
		owed.HoldsRead = true
		var err error
		owed.OriginHolds, h.originLags, err = ancestryBothWays(reader.repo(codeDir), owed.Tip, owed.OriginTip)
		return err
	}
	owed.LagsRead = true
	owed.OriginLags = h.originLags
	if !owed.OriginLags {
		logger.Warn("fabricengine: origin's code branch diverged from the owed tip, so the tip is left to its archive tag", "branch", owed.CodeBranch, "tip", owed.Tip, "origin", owed.OriginTip)
	}
	return nil
}

// readOwedTipNamed fetches the records branch and reads the tip the run's last transition names on its upstream.
func (h *handOverRead) readOwedTipNamed(reader *snapshotReader) error {
	owed := &h.facts.Owed
	owed.NamedRead = true
	recordsRepo := reader.repo(h.facts.PairRecordsDir)
	if err := recordsRepo.Fetch(); err != nil {
		return fmt.Errorf("fetch the records branch after the owed tip's push: %w", err)
	}
	upstream, hasUpstream, err := reader.upstream(h.facts.PairRecordsDir)
	if err != nil || !hasUpstream {
		return err
	}
	owed.NamedHasUpstream = true
	owed.Named, err = lastTransitionCodeTipOn(recordsRepo, upstream, h.req.Slug)
	return err
}

// readParentAhead reads what the parent branch holds beyond its upstream;
// a second call reads the parents of the one commit the pair's code tip does not hold.
// Another run's landing beyond the upstream leaves the branch alone, so the pair's tip is then not read.
func (h *handOverRead) readParentAhead(reader *snapshotReader) error {
	facts := &h.facts.Parent
	parentDir := h.facts.ParentDir
	parent := reader.repo(parentDir)
	if facts.Read {
		parents, err := parent.CommitParents(facts.Foreign()[0])
		facts.ParentsRead, facts.Parents = true, len(parents)
		return err
	}
	facts.Read = true
	branch, err := parent.CurrentBranch()
	if err != nil {
		return fmt.Errorf("read the branch checked out at %s: %w", parentDir, err)
	}
	facts.Branch = branch
	facts.Tip, err = reader.branchTip(parentDir, branch)
	if err != nil || facts.Tip == "" {
		return err
	}
	facts.Upstream, facts.HasUpstream, err = parent.Upstream(branch)
	if err != nil || !facts.HasUpstream || facts.Upstream == facts.Tip {
		return err
	}
	facts.Ahead, err = parent.CommitsNotIn(facts.Tip, facts.Upstream)
	if err != nil || len(facts.Ahead) == 0 {
		return err
	}
	publishable, err := holdsPublishableCommit(parent, parentDir, facts.Tip)
	if facts.Withheld = !publishable; err != nil || facts.Withheld {
		return err
	}
	firstParent, err := firstParentLog(parent, facts.Upstream+".."+facts.Tip)
	if err != nil {
		return fmt.Errorf("read the landings on %s beyond its upstream: %w", branch, err)
	}
	facts.OtherLandings = fabriccore.OtherRunLandings(firstParent, h.req.Slug)
	if len(facts.OtherLandings) > 0 {
		return nil
	}
	pairTip, err := reader.headCommit(h.facts.PairDir)
	if err != nil {
		return fmt.Errorf("read the tip of the pair at %s: %w", h.facts.PairDir, err)
	}
	facts.Own, err = parent.CommitsNotIn(pairTip, facts.Upstream)
	return err
}

// WriteHandOverMark writes this machine's hand-over mark of slug, replacing an earlier one.
func WriteHandOverMark(hubPath, slug string, mark fabriclayout.HandOverMark) error {
	path := fabriclayout.HandOverMarkPath(hubPath, slug)
	if err := state.WriteJSON(path, path+".lock", mark); err != nil {
		return fmt.Errorf("fabricengine: write the hand-over mark of %q: %w", slug, err)
	}
	return nil
}

// DropHandOverMark removes this machine's hand-over mark of slug,
// so an earlier mark never stops the pushes of a run taken back.
// An absent mark is no error.
func DropHandOverMark(hubPath, slug string) error {
	return dropHandOverMarkIf(hubPath, slug, func() (bool, error) { return true, nil })
}

// handOverMarkUnchanged reports whether the hand-over mark of slug on disk is still judged.
// The caller must hold the mark's lock.
func handOverMarkUnchanged(hubPath, slug string, judged fabriclayout.HandOverMark) (bool, error) {
	data, err := os.ReadFile(fabriclayout.HandOverMarkPath(hubPath, slug))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var current fabriclayout.HandOverMark
	if err := json.Unmarshal(data, &current); err != nil {
		return false, err
	}
	return current.Machine == judged.Machine && current.At == judged.At && current.Written.Equal(judged.Written), nil
}

// dropHandOverMarkIf removes this machine's hand-over mark of slug when confirm, asked under the mark's lock, says so.
// An absent mark is no error, and confirm is then not asked.
func dropHandOverMarkIf(hubPath, slug string, confirm func() (bool, error)) error {
	markPath := fabriclayout.HandOverMarkPath(hubPath, slug)
	if !pathPresent(markPath) {
		return nil
	}
	held, err := lock.AcquireWriteLock(markPath + ".lock")
	if err != nil {
		return fmt.Errorf("fabricengine: lock the hand-over mark of %q: %w", slug, err)
	}
	defer func() { _ = held.Release() }()
	if confirmed, err := confirm(); err != nil {
		return fmt.Errorf("fabricengine: read the hand-over mark of %q again: %w", slug, err)
	} else if !confirmed {
		return nil
	}
	req := pathRequest{
		what:      "drop this machine's hand-over mark of a run it takes back",
		container: filepath.Dir(markPath),
		target:    markPath,
		ownership: ownedHubScratch(fabriclayout.HubScratchDir(hubPath)),
		dirtiness: dirtinessNA("the mark is a marker fabric wrote for this machine, never operator content"),
		force:     false,
	}
	if err := removePath(NewMutations(hubPath), req); err != nil {
		return fmt.Errorf("fabricengine: drop the hand-over mark of %q: %w", slug, err)
	}
	return nil
}

// OriginParentRunStatus reads the run record of slug at the upstream tip of a parent pair's records branch.
// parent names the parent pair, and "" names the prime.
// It fetches that branch first, so the answer does not depend on an earlier fetch.
// at names the record's place as "<path> at <tip> in <records worktree>", for a parse error.
// found is false when the branch has no upstream or the tip holds no record.
func OriginParentRunStatus(prime *lymcwd.Location, slug, parent string) (status []byte, at string, found bool, err error) {
	location := prime
	if parent != "" {
		location, err = lymcwd.NamedWorktree(prime.HubPath, parent)
		if err != nil {
			return nil, "", false, err
		}
	}
	return originRecordRunStatus(newSnapshotReader(prime.HubPath, nil), location, slug, fmt.Sprintf("fetch the records branch of the parent %q", parent))
}

// OriginBattenStatus reads the batten run record of slug at the tip of the prime's records branch on origin.
// at names the record's place as "<path> at <tip> in <records worktree>", for a parse error.
// found is false when the branch has no upstream or the tip holds no record.
// The fetch goes through the network gate ctx carries, ahead of the process's installed gate; a nil ctx carries none.
// The end of ctx also ends a remote git call that runs under it.
func OriginBattenStatus(ctx context.Context, prime *lymcwd.Location, slug string) (status []byte, at string, found bool, err error) {
	reader := newSnapshotReader(prime.HubPath, nil)
	reader.network = ctx
	return originRecordRunStatus(reader, prime, slug, "fetch the prime's records branch")
}

// originRecordRunStatus reads the run record of slug at the upstream tip of location's records branch, fetching it first.
func originRecordRunStatus(reader *snapshotReader, location *lymcwd.Location, slug, fetchFailure string) (status []byte, at string, found bool, err error) {
	recordsWorktree := RecordsWorktree(location)
	records := reader.repo(recordsWorktree)
	if err := records.Fetch(); err != nil {
		return nil, "", false, fmt.Errorf("fabricengine: %s: %w", fetchFailure, err)
	}
	upstream, hasUpstream, err := upstreamSHAAt(records, recordsWorktree)
	if err != nil || !hasUpstream {
		return nil, "", false, err
	}
	status, statusPath, found, err := originStatusBytesAtTip(records, location, recordsWorktree, upstream, slug)
	if err != nil || !found {
		return nil, "", false, err
	}
	return status, fmt.Sprintf("%s at %s in %s", statusPath, upstream, recordsWorktree), true, nil
}

// lastTransitionCodeTipOn returns the Warp-SHA trailer of the newest commit on ref that marks slug's transition.
// Other records commits carry a Warp-SHA trailer too and are skipped.
// It returns an empty tip when no commit marks one.
func lastTransitionCodeTipOn(repo *gitrepo.Repo, ref, slug string) (tip string, err error) {
	commit, found, err := lastTransitionCommitOn(repo, ref, slug)
	if err != nil || !found {
		return "", err
	}
	tip, _ = fabriccore.TrailerValue(commit.Message, fabriclayout.WarpSHATrailerKey)
	return tip, nil
}

// lastTransitionCommitOn returns the newest commit on ref's first-parent line whose Run-Transition trailer is slug.
func lastTransitionCommitOn(repo *gitrepo.Repo, ref, slug string) (commit gitrepo.LogCommit, found bool, err error) {
	marksSlug := func(message string) bool {
		run, _ := fabriccore.TrailerValue(message, fabriclayout.TransitionTrailerKey)
		return run == slug
	}
	commits, err := repo.Log(ref, gitrepo.LogQuery{FirstParent: true, MessageFilter: marksSlug, Limit: 1})
	if err != nil {
		return gitrepo.LogCommit{}, false, fmt.Errorf("read the records history of %q at %s: %w", slug, ref, err)
	}
	if len(commits) == 0 {
		return gitrepo.LogCommit{}, false, nil
	}
	return commits[0], true, nil
}
