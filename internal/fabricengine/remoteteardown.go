// remoteteardown.go implements the remote half of a teardown, which no command waits on:
// a detached child holds the pair's teardown lock exclusive until the job's last remote step ends.
// It holds the hold through which a command keeps the lock across the handover, the child's body,
// and the notice of a failed remote step.

package fabricengine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// The one line the teardown child answers on its signal stream once it has tried the lock.
const (
	teardownHeldSignal = "held"
	teardownBusySignal = "busy"
)

// remoteOutcome is what the remote steps of a job did.
// Only an outcome whose steps ran in process carries anything;
// a handed-over job's outcome is the zero value with handedOff set.
type remoteOutcome struct {
	ran             bool
	handedOff       bool
	teardown        fabriccore.TeardownOutcome
	discard         fabriclayout.DiscardResult
	discardSnapshot fabriccore.Snapshot
	err             error
	// then is what the job's follow-up did, nil when the job has none or its own steps stopped first.
	then *remoteOutcome
	// taskDiscardErr is the failure of the task branch's discard the job's DiscardTask asked for.
	taskDiscardErr error
}

// failure returns the first failure among the job's steps, its follow-up's and the task branch's discard.
func (o remoteOutcome) failure() error {
	if o.err != nil {
		return o.err
	}
	if o.then != nil {
		if err := o.then.failure(); err != nil {
			return err
		}
	}
	return o.taskDiscardErr
}

// teardownChildReadHook, nil in production, runs just before the job's snapshot is read.
var teardownChildReadHook func()

// runRemoteTeardown runs job's remote steps from the location l of job.Worktree, recording on rec.
// The job's follow-up runs next, once the job's own steps ended with no failure that stopped them.
// The task branch's discard that job.DiscardTask asks for runs last, once neither stopped on a failure.
// The caller holds the teardown lock;
// sleep is called between archive-tag push attempts.
func runRemoteTeardown(rec *Mutations, l *lymcwd.Location, job fabriccore.TeardownJob, sleep func(time.Duration)) remoteOutcome {
	if teardownChildReadHook != nil {
		teardownChildReadHook()
	}
	out := runRemoteTeardownSteps(rec, l, job, sleep)
	if job.Then != nil && out.err == nil {
		then := runRemoteTeardownSteps(rec, l, *job.Then, sleep)
		out.then = &then
	}
	if job.DiscardTask && out.failure() == nil {
		out.taskDiscardErr = discardTaskBranchHeld(rec, l, job, sleep)
	}
	return out
}

// discardTaskBranchHeld archives and deletes the task branch of job's slug, locally and on origin.
// It runs under the teardown lock its caller holds.
func discardTaskBranchHeld(rec *Mutations, l *lymcwd.Location, job fabriccore.TeardownJob, sleep func(time.Duration)) error {
	cfg, err := LoadConfig(ConfigDirs(l))
	if err != nil {
		return fmt.Errorf("discard the task branch of %q: load the fabric config: %w", job.Slug, err)
	}
	held := &inProcessHold{rec: rec, location: l, release: func() {}, sleep: sleep}
	// The job of the slug's own branch follows when the pair stood on another's.
	own := job
	if job.Then != nil {
		own = *job.Then
	}
	_, _, _, err = NewTopology(cfg).discardUnderHold(rec, l, job.Slug, handedBranch(own.WarpBranch), job.Rerun, held)
	return err
}

// runRemoteTeardownSteps runs the remote steps of job alone.
func runRemoteTeardownSteps(rec *Mutations, l *lymcwd.Location, job fabriccore.TeardownJob, sleep func(time.Duration)) remoteOutcome {
	out := remoteOutcome{ran: true}
	run := newTeardownRun(l, job)
	snapshot, err := runRule(fabriccore.TeardownChild, fabriccore.TeardownChild(fabriccore.Snapshot{}), run.reads, nil, run.env(rec, sleep), nil)
	if err != nil {
		out.err = archiveReadError(err)
		return out
	}

	out.teardown = fabriccore.TeardownResult(snapshot)
	for _, outcome := range snapshot.Outcomes {
		if discard := outcome.Produced.Discard; discard != nil {
			out.discardSnapshot = *discard
			if verdict := fabriccore.DiscardVerdict(*discard); !verdict.ArchiveFailed {
				out.discard = fabriclayout.DiscardResult{ArchiveTags: verdict.ArchiveTags, OriginDeleted: verdict.OriginDeleted}
			}
		}
	}
	failed, stopped := fabriccore.TeardownFailure(snapshot)
	switch {
	case stopped:
		out.err = failed.Err
	case out.teardown.ArchiveError != "":
		// With no failed action, the archive error is a failed read's, returned with its chain.
		out.err = fmt.Errorf("%w: %w", ErrArchiveFailed, run.readErr)
	}
	if out.teardown.RecordsRootError != "" {
		out.teardown.RecordsRootError = out.err.Error()
	}
	return out
}

// pushOwedTagsByRule pushes the archive tags of job's slug that an earlier teardown made locally and origin lacks.
// A nil sleep sleeps for real between a push's attempts.
// Every returned error wraps ErrArchiveFailed.
func pushOwedTagsByRule(rec *Mutations, l *lymcwd.Location, job fabriccore.TeardownJob, sleep func(time.Duration)) error {
	run := newTeardownRun(l, job)
	snapshot, err := runRule(fabriccore.OwedTagPushes, fabriccore.OwedTagPushes(fabriccore.Snapshot{}), run.reads, nil, run.env(rec, sleep), nil)
	if err != nil {
		return archiveReadError(err)
	}
	if failed, stopped := fabriccore.TeardownFailure(snapshot); stopped {
		return failed.Err
	}
	for _, failure := range snapshot.ReadFailures {
		if failure.Field == fabriccore.FieldArchiveTags {
			return fmt.Errorf("%w: %w", ErrArchiveFailed, run.readErr)
		}
	}
	return nil
}

// archiveReadError returns err, from reading a teardown job's snapshot, as an error that wraps ErrArchiveFailed.
func archiveReadError(err error) error {
	return fmt.Errorf("%w: %w", ErrArchiveFailed, readError(err))
}

// teardownRun reads the snapshot of one teardown job.
type teardownRun struct {
	location *lymcwd.Location
	job      fabriccore.TeardownJob
	reads    *snapshotReader
	// recordsRoot is the records repository's root, empty for a discard.
	recordsRoot string
	// readErr is the error of the field read that failed.
	readErr error
}

// newTeardownRun returns a run that reads the snapshot of job at l.
func newTeardownRun(l *lymcwd.Location, job fabriccore.TeardownJob) *teardownRun {
	run := &teardownRun{location: l, job: job}
	run.reads = run.reader()
	return run
}

// env returns the environment a rule of the job runs in, which records on rec
// and calls sleep between a push's attempts.
func (r *teardownRun) env(rec *Mutations, sleep func(time.Duration)) *runEnv {
	env := newRunEnv(nil, r.location, rec, r.reads)
	env.sleep = sleep
	return env
}

// dir returns the directory of store: the location's worktree for the code store, and otherwise recordsRoot.
func (r *teardownRun) dir(store fabriccore.Store) string {
	if store == fabriccore.StoreCode {
		return r.location.WorktreePath()
	}
	return r.recordsRoot
}

// reader returns the reader of a teardown job's fields.
// The archive tags and origin's tips are cursors: each ask reads the next store the rule needs them of.
func (r *teardownRun) reader() *snapshotReader {
	reader := newSnapshotReader(r.location.HubPath, nil)
	field := func(field fabriccore.Field, cursor bool, read func(facts *fabriccore.TeardownFacts) (fabriccore.Store, error)) {
		readField := func(snapshot *fabriccore.Snapshot) error {
			store, err := read(&snapshot.Teardown)
			if err != nil {
				r.readErr = err
				return &fieldReadError{Field: field, Store: store, Err: err}
			}
			return nil
		}
		if cursor {
			reader.cursorField(field, readField)
		} else {
			reader.field(field, readField)
		}
	}
	field(fabriccore.FieldLocalRefs, false, r.readLocalSides)
	field(fabriccore.FieldArchiveTags, true, r.readOriginTags)
	field(fabriccore.FieldTeardownOrigin, true, func(facts *fabriccore.TeardownFacts) (fabriccore.Store, error) {
		if r.job.Kind != fabriccore.TeardownKindDiscard && facts.Records.HasOrigin && !facts.Records.TipRead {
			return fabriccore.StoreRecords, r.readRecordsTips(&facts.Records)
		}
		r.readTaskTip(&facts.Code)
		return fabriccore.StoreCode, nil
	})
	field(fabriccore.FieldTeardownAncestry, false, func(facts *fabriccore.TeardownFacts) (fabriccore.Store, error) {
		var err error
		facts.Records.OriginBehind, err = isAncestorOrEqual(r.reads.repo(r.recordsRoot), facts.Records.OriginTip, facts.Records.Tip)
		if err != nil {
			err = fmt.Errorf("compare the origin and local tips of weft branch %q: %w", r.job.WeftBranch, err)
		}
		facts.Records.BehindRead = err == nil
		return fabriccore.StoreRecords, err
	})
	return reader
}

// readLocalSides reads into facts the job, the origin remote's name and what each store the job needs holds locally.
// Of each store's archive tags it keeps those whose push publishes no secret.
// It also sets recordsRoot, unless the job is a discard.
// The store it returns is the one a returned error belongs to.
func (r *teardownRun) readLocalSides(facts *fabriccore.TeardownFacts) (fabriccore.Store, error) {
	facts.Job, facts.OriginRemote = r.job, originRemoteName
	var err error
	if r.job.Kind != fabriccore.TeardownKindDiscard {
		if r.recordsRoot, err = RecordsRepoRoot(r.location); err != nil {
			return fabriccore.StoreRecords, fmt.Errorf("resolve weft repo: %w", err)
		}
		if facts.Records, err = r.readLocalSide(r.recordsRoot); err != nil {
			return fabriccore.StoreRecords, err
		}
		if facts.Records.LocalTags, err = r.publishableTags(r.recordsRoot, facts.Records.LocalTags); err != nil {
			return fabriccore.StoreRecords, err
		}
	}
	if r.job.Kind == fabriccore.TeardownKindDiscard || r.job.DeleteTaskOnOrigin {
		if facts.Code, err = r.readLocalSide(r.location.WorktreePath()); err == nil {
			facts.Code.LocalTags, err = r.publishableTags(r.location.WorktreePath(), facts.Code.LocalTags)
		}
	}
	return fabriccore.StoreCode, err
}

// publishableTags returns those of tags in the store at dir whose push publishes no secret.
func (r *teardownRun) publishableTags(dir string, tags []string) ([]string, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	refs, err := r.reads.localRefs(dir)
	if err != nil {
		return nil, fmt.Errorf("list the local archive tags of %q in %s: %w", r.job.Slug, dir, err)
	}
	var publishable []string
	for _, tag := range tags {
		ok, err := holdsPublishableCommit(r.reads.repo(dir), dir, refs["refs/tags/"+tag])
		if err != nil {
			return nil, err
		}
		if ok {
			publishable = append(publishable, tag)
		}
	}
	return publishable, nil
}

// readLocalSide reads whether the store at dir has an origin remote and, if it has,
// the slug's local archive tags there, sorted.
// A failed lookup of origin's URL is recorded on the side and never fails the read.
func (r *teardownRun) readLocalSide(dir string) (fabriccore.TeardownSide, error) {
	if _, urlErr := r.reads.repo(dir).RemoteURL(originRemoteName); urlErr != nil {
		return fabriccore.TeardownSide{OriginError: urlErr.Error()}, nil
	}
	side := fabriccore.TeardownSide{HasOrigin: true}
	refs, err := r.reads.localRefs(dir)
	if err != nil {
		return side, fmt.Errorf("push the archive tags of %q that only %s holds: list the local archive tags: %w", r.job.Slug, dir, err)
	}
	prefix := "refs/tags/" + fabriclayout.ArchiveTagPrefix + r.job.Slug + "/"
	for ref := range refs {
		if strings.HasPrefix(ref, prefix) {
			side.LocalTags = append(side.LocalTags, strings.TrimPrefix(ref, "refs/tags/"))
		}
	}
	slices.Sort(side.LocalTags)
	return side, nil
}

// readOriginTags reads into facts the slug's archive tags on origin, for the next store the rule needs them of.
// It reads none when no store needs them.
// The store it returns is the one it read for, or a returned error belongs to.
func (r *teardownRun) readOriginTags(facts *fabriccore.TeardownFacts) (fabriccore.Store, error) {
	store, needed := facts.TagsToList()
	if !needed {
		return store, nil
	}
	dir := r.dir(store)
	tags, err := remoteTagsUnder(r.reads, dir, fabriclayout.ArchiveTagPrefix+r.job.Slug+"/", 0)
	if err != nil {
		return store, fmt.Errorf("push the archive tags of %q that only %s holds: list the archive tags on %q: %w", r.job.Slug, dir, originRemoteName, err)
	}
	side := &facts.Records
	if store == fabriccore.StoreCode {
		side = &facts.Code
	}
	side.OriginTags, side.OriginTagsRead = tags, true
	return store, nil
}

// readRecordsTips reads the tip the records branch is archived at and origin's tip of it, fetched when it differs.
// The archive tip is the first parent of a held records commit, so nothing pushed to origin reaches that commit.
func (r *teardownRun) readRecordsTips(side *fabriccore.TeardownSide) error {
	root, branch, tip := r.recordsRoot, r.job.WeftBranch, r.job.WeftTip
	var err error
	switch {
	case r.job.RecordsHold != "":
		tip, err = r.reads.heldCeiling(root, r.job.RecordsHold)
	case tip == "":
		tip, err = localOrFetchedBranchTip(r.reads, root, branch)
	}
	if err != nil {
		return err
	}
	if tip == "" {
		side.TipRead = true
		return nil
	}

	repo := r.reads.repo(root)
	originTip, err := remoteHeadTip(repo, root, branch)
	if err != nil {
		return fmt.Errorf("push archive tag %q to %q: read the tip of weft branch %q there: %w", fabriclayout.ArchiveTagName(r.job.Slug, tip), originRemoteName, branch, err)
	}
	if originTip != "" && originTip != tip {
		if _, err := repo.FetchWithArgs(originRemoteName, originTip); err != nil {
			return fmt.Errorf("fetch the tip %s of weft branch %q from %q: %w", originTip, branch, originRemoteName, err)
		}
		if r.job.Kind == fabriccore.TeardownKindRemove {
			if side.OriginHoldsTip, err = isAncestorOrEqual(repo, tip, originTip); err != nil {
				return fmt.Errorf("compare the local and origin tips of weft branch %q: %w", branch, err)
			}
		}
	}
	side.Tip, side.OriginTip, side.TipRead = tip, originTip, true
	return nil
}

// localOrFetchedBranchTip returns the tip of the local branch, or else of origin's copy, which it fetches.
// It returns an empty SHA when the branch is in neither place.
func localOrFetchedBranchTip(reads *snapshotReader, root, branch string) (string, error) {
	if tip, err := reads.branchTip(root, branch); err != nil || tip != "" {
		return tip, err
	}
	tip, err := remoteHeadTip(reads.repo(root), root, branch)
	if err != nil {
		var gitErr *gitexec.GitError
		if errors.As(err, &gitErr) {
			return "", fmt.Errorf("look up weft branch %q on %q: %w", branch, originRemoteName, gitErr)
		}
		return "", err
	}
	if tip == "" {
		return "", nil
	}
	// The tip is fetched by SHA, so the answer never rests on FETCH_HEAD.
	// Another fetch of the worktree can rewrite FETCH_HEAD once the lock is released.
	if _, err := reads.repo(root).FetchWithArgs(originRemoteName, tip); err != nil {
		return "", fmt.Errorf("fetch weft branch %q from %q: %w", branch, originRemoteName, err)
	}
	return tip, nil
}

// readTaskTip reads origin's tip of the task branch and fetches it, so that its objects are local.
// For a job a discard follows, it also reads whether the parent branch contains that tip.
// A failed lookup or fetch is recorded on the side and never fails the read.
func (r *teardownRun) readTaskTip(side *fabriccore.TeardownSide) {
	repoDir, branch := r.location.WorktreePath(), r.job.WarpBranch
	side.TipRead = true
	tip, err := remoteHeadTip(r.reads.repo(repoDir), repoDir, branch)
	if err != nil {
		side.TipError = err.Error()
		return
	}
	if tip == "" {
		return
	}
	if _, err := r.reads.repo(repoDir).FetchWithArgs(originRemoteName, "refs/heads/"+branch); err != nil {
		side.TipError = fmt.Sprintf("fetch task branch %s from %s: %v", branch, originRemoteName, err)
		return
	}
	side.OriginTip = tip
	if r.job.DiscardFollows {
		side.TipInParent = parentContains(r.reads.repo(repoDir), r.job.ParentBranch, tip)
	}
}

// archiveTagPushOf returns the hand push of slug's archive tag at tip from the store at dir.
// It is nil when tip or dir is empty, when the store's archive prefix cannot be read,
// when the push would publish a secret, or when that cannot be checked.
func archiveTagPushOf(reader *snapshotReader, dir, slug, tip string) *fabriccore.ArchiveTagPush {
	if tip == "" || dir == "" {
		return nil
	}
	if publishable, err := holdsPublishableCommit(reader.repo(dir), dir, tip); err != nil || !publishable {
		return nil
	}
	ns, err := archiveTagNamespaceAt(reader, dir)
	if err != nil {
		return nil
	}
	tag := fabriclayout.ArchiveTagName(slug, tip)
	return &fabriccore.ArchiveTagPush{Dir: dir, Tag: tag, Destination: ns.Tag(tag), Remote: originRemoteName}
}

// noticeRemoteTeardown logs every failed remote step of job and of its follow-up and mails the hub's orch one line.
// A kept branch is no failure and mails nothing.
// weftRoot is the records repository's root, empty when it could not be found.
// It returns the failed steps it named.
func noticeRemoteTeardown(reader *snapshotReader, hubPath string, job fabriccore.TeardownJob, out remoteOutcome, weftRoot string) []fabriccore.TeardownStepFailure {
	failures := teardownFailures(reader, job, out, weftRoot)
	if len(failures) == 0 {
		logger.Info("fabricengine: remote teardown done", "slug", job.Slug, "kind", job.Kind, "weft_kept", out.teardown.WeftRemoteKeptReason, "task_kept", out.teardown.TaskKept)
		return nil
	}
	postRemoteTeardownNotice(hubPath, job.Slug, fabriccore.TeardownNotice(job.Slug, failures))
	return failures
}

// teardownFailures returns the failed remote steps of job and then those of its follow-up, in the order they ran.
func teardownFailures(reader *snapshotReader, job fabriccore.TeardownJob, out remoteOutcome, weftRoot string) []fabriccore.TeardownStepFailure {
	// Only a failure that stopped the steps names a hand push, so a clean outcome reads no store.
	var push *fabriccore.ArchiveTagPush
	if out.err != nil {
		if job.Kind == fabriccore.TeardownKindDiscard {
			push = archiveTagPushOf(reader, job.Worktree, job.Slug, job.TaskTip)
		} else {
			push = archiveTagPushOf(reader, weftRoot, job.Slug, job.WeftTip)
		}
	}
	outcome := out.teardown
	if out.err != nil {
		outcome.ArchiveError = out.err.Error()
	}
	if out.taskDiscardErr != nil {
		outcome.TaskDiscardError = out.taskDiscardErr.Error()
	}
	failures := fabriccore.FailedTeardownSteps(job, outcome, push)
	if job.Then != nil && out.then != nil {
		failures = append(failures, teardownFailures(reader, *job.Then, *out.then, weftRoot)...)
	}
	return failures
}

// noticeUnreadRemoteTeardown logs and mails that the remote teardown of slug failed at reading its job,
// for the reason readErr gives.
// The notice's way forward is the one for a job of unknown kind.
func noticeUnreadRemoteTeardown(hubPath, slug string, readErr error) {
	postRemoteTeardownNotice(hubPath, slug, fmt.Sprintf("the remote teardown of %s failed at reading its job: %v; way forward: %s", slug, readErr, fabriccore.UnknownKindWayForward(slug)))
}

// NoticeRemoteTeardownEnded logs and mails that the remote teardown of slug ended before its last step, for the reason given.
// The notice's way forward is the one for a job of unknown kind.
func NoticeRemoteTeardownEnded(hubPath, slug, reason string) {
	postRemoteTeardownNotice(hubPath, slug, fmt.Sprintf("the remote teardown of %s ended before its last step: %s; way forward: %s", slug, reason, fabriccore.UnknownKindWayForward(slug)))
}

// postRemoteTeardownNotice logs line at Warn and mails it to the hub's orch through the installed notifier, if any.
// The notice's topic names the slug's remote teardown, so a newer one replaces one the orch has not read.
func postRemoteTeardownNotice(hubPath, slug, line string) {
	logger.Warn("fabricengine: "+line, "slug", slug)
	notifier := installedPushNotifier.Load()
	if notifier == nil {
		return
	}
	if _, err := (*notifier)(hubPath, fabriclayout.PushNotice{Line: line, Topic: "remote-teardown/" + slug}); err != nil {
		logger.Warn("fabricengine: remote teardown notice not posted", "slug", slug, "error", err)
	}
}

// teardownHold keeps a slug's teardown lock exclusive until the job handed to finish has run.
type teardownHold interface {
	// finish runs or hands over job and releases the lock once its last remote step ends;
	// a nil job releases it at once.
	finish(job *fabriccore.TeardownJob) remoteOutcome
}

// holdTeardown takes slug's teardown lock exclusive for a teardown whose remote steps follow its local ones.
// It waits for the lock, or with try set makes one attempt.
// With handOff set, outside a test binary, the job given to the returned hold runs in a detached child,
// which holds the lock, and the caller does not wait for the job.
// Otherwise the job runs in process, before the lock is released.
// A lock file the call brings into being is recorded in lockRec, and an in-process job's steps in rec.
func (t *Topology) holdTeardown(lockRec, rec *Mutations, l *lymcwd.Location, slug string, try bool, rerun string, handOff bool) (teardownHold, error) {
	if !handOff || testing.Testing() {
		release, err := t.lockPairTeardown(lockRec, l, slug, try, rerun)
		if err != nil {
			return nil, err
		}
		return &inProcessHold{rec: rec, location: l, release: release, sleep: t.archiveSleep, childEnds: t.teardownChildEnds}, nil
	}
	exe, err := selfexec.LymBinary()
	if err != nil {
		return nil, fmt.Errorf("start the teardown child of %q: %w", slug, err)
	}
	return spawnTeardownHold(lockRec, l, slug, try, exe, teardownChildArgs(slug, try, t.teardownWait), rerun)
}

// inProcessHold is a teardownHold whose lock this process holds and whose job it runs.
type inProcessHold struct {
	rec      *Mutations
	location *lymcwd.Location
	release  func()
	sleep    func(time.Duration)
	// childEnds makes finish leave a job as a detached child that ended before its first remote step leaves it.
	childEnds bool
}

// finish, with childEnds set, records job as a pending teardown and drops it unrun.
func (h *inProcessHold) finish(job *fabriccore.TeardownJob) remoteOutcome {
	defer h.release()
	if job == nil {
		return remoteOutcome{}
	}
	if h.childEnds {
		if err := writePendingTeardown(h.location.HubPath, *job, time.Now()); err != nil {
			logger.Warn("fabricengine: pending teardown record not written", "slug", job.Slug, "error", err)
		}
		return remoteOutcome{handedOff: true}
	}
	return runRemoteTeardown(h.rec, h.location, *job, h.sleep)
}

// childHold is a teardownHold whose lock a detached child holds and whose job that child runs.
type childHold struct {
	hubPath string
	slug    string
	cmd     *exec.Cmd
	stdin   io.WriteCloser
}

// finish writes job to the child and returns at once, leaving the child to run it.
// It records the teardown as pending first, so a child that ends before the job does leaves a record that names it.
// A nil job closes the child's input and waits for it to release the lock.
func (h *childHold) finish(job *fabriccore.TeardownJob) remoteOutcome {
	if job == nil {
		_ = h.stdin.Close()
		_ = h.cmd.Wait()
		return remoteOutcome{}
	}
	handed := *job
	handed.ExemptPause = pauserecord.GateExemptsAll()
	if err := writePendingTeardown(h.hubPath, handed, time.Now()); err != nil {
		logger.Warn("fabricengine: pending teardown record not written", "slug", h.slug, "error", err)
	}
	if err := json.NewEncoder(h.stdin).Encode(handed); err != nil {
		NoticeRemoteTeardownEnded(h.hubPath, h.slug, fmt.Sprintf("its job could not be handed to the child: %v", err))
	}
	_ = h.stdin.Close()
	go func() { _ = h.cmd.Wait() }()
	return remoteOutcome{handedOff: true}
}

// teardownChildArgs returns the command-line arguments of slug's teardown child,
// which waits at most wait for the lock, or with try set makes one attempt.
func teardownChildArgs(slug string, try bool, wait time.Duration) []string {
	args := []string{"fabric", fabriclayout.TeardownChildVerb, "--" + fabriclayout.TeardownChildSlugFlag, slug, "--" + fabriclayout.TeardownChildWaitFlag, wait.String()}
	if try {
		args = append(args, "--"+fabriclayout.TeardownChildTryFlag)
	}
	return args
}

// spawnTeardownHold starts the detached teardown child of slug, running exe with args in the hub's Bolt checkout.
// It returns the child's hold once the child answers that it holds the lock.
// The lock file the child brings into being is recorded in rec.
func spawnTeardownHold(rec *Mutations, l *lymcwd.Location, slug string, try bool, exe string, args []string, rerun string) (teardownHold, error) {
	lockPath := fabriclayout.TeardownLockPath(l.HubPath, slug)
	existed := pathPresent(lockPath)
	cmd := exec.Command(exe, args...)
	cmd.Dir = fabriclayout.BoltDir(l.HubPath)
	proc.Detach(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("start the teardown child of %q: %w", slug, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("start the teardown child of %q: %w", slug, err)
	}
	if err := cmd.Start(); err != nil {
		logger.Warn("fabricengine: spawn teardown child failed", "exe", exe, "args", args, "error", err)
		return nil, fmt.Errorf("start the teardown child of %q: %w", slug, err)
	}
	pid := cmd.Process.Pid
	logger.Info("fabricengine: spawned teardown child", "exe", exe, "args", args, "dir", cmd.Dir, "pid", pid)
	if err := runproc.Register(fabriclayout.RunProcDir(filepath.Dir(cmd.Dir)), slug, runproc.ChildRecord(pid, runproc.RoleTeardown, args)); err != nil {
		logger.Warn("fabricengine: teardown child not registered", "slug", slug, "pid", pid, "error", err)
	}

	line, readErr := bufio.NewReader(stdout).ReadString('\n')
	if !existed && pathPresent(lockPath) {
		rec.Append(fabriclayout.KindFileWritten, lockPath, "")
	}
	answer := strings.TrimSpace(line)
	if answer == teardownHeldSignal {
		return &childHold{hubPath: l.HubPath, slug: slug, cmd: cmd, stdin: stdin}, nil
	}
	_ = stdin.Close()
	_ = cmd.Wait()
	if answer == teardownBusySignal {
		return nil, teardownLockRefusal(lockPath, slug, try, rerun)
	}
	if answer == "" && readErr != nil {
		answer = readErr.Error()
	}
	return nil, fmt.Errorf("the teardown child of %q did not take the teardown lock: %s", slug, answer)
}

// RunTeardownChild is the body of the detached teardown child of slug in the hub at hubPath.
// It takes the slug's teardown lock exclusive: with try set, in one attempt; otherwise waiting at most wait.
// It writes one line to signal: held, busy, or the error that kept it from the lock.
// Holding the lock, it runs the remote steps of the job in jobIn, which must end after the job, and releases the lock.
// An empty input means the teardown ended without remote steps and wrote no pending-teardown record,
// so a record of the slug on disk is an earlier teardown's and is kept.
// A failed remote step, or a job it cannot read, is logged and mailed to the hub's orch.
// A job that ran with no failed step removes the slug's pending-teardown record; a failed step keeps it.
func RunTeardownChild(hubPath, slug string, try bool, wait time.Duration, jobIn io.Reader, signal io.Writer) error {
	lockPath := fabriclayout.TeardownLockPath(hubPath, slug)
	held, acquired, err := takeTeardownChildLock(hubPath, slug, lockPath, try, wait)
	if err != nil {
		fmt.Fprintf(signal, "error %v\n", err)
		return err
	}
	if !acquired {
		fmt.Fprintln(signal, teardownBusySignal)
		return nil
	}
	defer func() { _ = held.Release() }()
	if _, err := fmt.Fprintln(signal, teardownHeldSignal); err != nil {
		err = fmt.Errorf("answer the teardown parent of %q: %w", slug, err)
		NoticeRemoteTeardownEnded(hubPath, slug, err.Error())
		return err
	}

	raw, err := io.ReadAll(jobIn)
	if err != nil {
		err = fmt.Errorf("read the remote teardown job of %q: %w", slug, err)
		noticeUnreadRemoteTeardown(hubPath, slug, err)
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		logger.Info("fabricengine: the teardown ended with no remote steps", "slug", slug)
		return nil
	}
	var job fabriccore.TeardownJob
	if err := json.Unmarshal(raw, &job); err != nil {
		err = fmt.Errorf("read the remote teardown job of %q: %w", slug, err)
		noticeUnreadRemoteTeardown(hubPath, slug, err)
		return err
	}
	if job.ExemptPause {
		defer pauserecord.SetGateExemptAll()()
	}
	reader := newSnapshotReader(hubPath, nil)
	l, err := lymcwd.ResolveWorktree(job.Worktree)
	if err != nil {
		out := remoteOutcome{err: fmt.Errorf("resolve the worktree %s: %w", job.Worktree, err)}
		keepFailedTeardown(hubPath, job, noticeRemoteTeardown(reader, hubPath, job, out, ""))
		return out.err
	}
	out := runRemoteTeardown(NewMutations(hubPath), l, job, nil)
	weftRoot := ""
	if out.failure() != nil {
		if root, rootErr := RecordsRepoRoot(l); rootErr == nil {
			weftRoot = root
		}
	}
	failures := noticeRemoteTeardown(reader, hubPath, job, out, weftRoot)
	if len(failures) == 0 {
		clearPendingTeardown(hubPath, slug)
		return nil
	}
	keepFailedTeardown(hubPath, job, failures)
	return nil
}

// takeTeardownChildLock takes slug's teardown lock at lockPath exclusive:
// with try set, in one attempt; otherwise waiting at most wait.
// It returns the lock and reports whether it got it.
func takeTeardownChildLock(hubPath, slug, lockPath string, try bool, wait time.Duration) (*lock.FileLock, bool, error) {
	if err := ensureTeardownLockDir(hubPath, slug); err != nil {
		return nil, false, err
	}
	if try {
		return lock.TryAcquireWriteLock(lockPath)
	}
	return lock.AcquireWriteLockWithin(lockPath, wait)
}

// discardTaskBranchOnOrigin runs the remote half of a discard, under the teardown lock the caller holds.
// It returns the snapshot the discard ended on.
func discardTaskBranchOnOrigin(rec *Mutations, l *lymcwd.Location, job fabriccore.TeardownJob, sleep func(time.Duration)) (fabriccore.Snapshot, error) {
	read := &discardRead{
		location: l,
		facts: fabriccore.DiscardFacts{
			Slug: job.Slug, Rerun: job.Rerun, Worktree: job.Worktree, Branch: job.WarpBranch, LocalTip: job.TaskTip,
		},
	}
	snapshot, _, err := read.run(rec, sleep, fabriccore.DiscardOriginRule)
	return snapshot, err
}
