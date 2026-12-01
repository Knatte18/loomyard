// export_test.go exposes the warp and weft fields.
// It also exposes the destructive gate's unexported executors and ownership predicates.
// Files in package fabricengine_test drive them directly, not through an application-level verb;
// that verb's own higher-level checks would short-circuit before the gate is reached.

package fabricengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// PushWeft pushes unpushed records commits into the origin namespace, with no push lock, retry or failure record.
// It records the push when it advanced the branch.
// It does nothing when opts.SkipGit or opts.SkipPush is set.
func (f *Fabric) PushWeft(opts SyncOptions) (res fabriclayout.PushResult, err error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	defer func() { res.Mutations = rec.Snapshot() }()

	if opts.SkipGit || opts.SkipPush {
		return fabriclayout.PushResult{}, nil
	}

	ns, err := originNamespaceAt(f.weftPath)
	if err != nil {
		return fabriclayout.PushResult{}, err
	}
	hadUnpushed, hadUnpushedErr := f.records.HasUnpushed()
	if err := f.records.PushCoalesced(ns); err != nil {
		return fabriclayout.PushResult{}, err
	}
	recordPushIfAdvanced(rec, f.records, "records", f.weftPath, hadUnpushed, hadUnpushedErr)

	return fabriclayout.PushResult{}, nil
}

// PushClassifiedSnapshotForTest runs the push of one side at path and returns the snapshot its phases read.
func PushClassifiedSnapshotForTest(hubPath, side, path string, opts SyncOptions) (fabriccore.Snapshot, error) {
	job := &pushJob{rec: NewMutations(hubPath), hubPath: hubPath, side: side, path: path, opts: opts, repo: gitrepo.New(path)}
	return job.run(nil)
}

// FastForwardPairSnapshotForTest runs a fast-forward of f and returns the snapshot it ended on beside its result.
func FastForwardPairSnapshotForTest(f *Fabric, opts SyncOptions) (fabriccore.Snapshot, fabriclayout.FastForwardResult, error) {
	return f.runFastForward(opts)
}

// AddSnapshotForTest runs an add as Add does and returns the snapshot it ended on beside its result.
func AddSnapshotForTest(t *Topology, l *lymcwd.Location, slug string, opts AddOptions) (fabriccore.Snapshot, fabriclayout.AddResult, error) {
	rec := NewMutations(l.HubPath)
	snapshot, err := t.runAdd(rec, l, slug, opts)
	var result fabriclayout.AddResult
	if err == nil {
		result = fabriccore.AddVerdict(snapshot).Result
	}
	result.Mutations = rec.Snapshot()
	return snapshot, result, err
}

// CheckoutSnapshotForTest runs a checkout as Checkout does and returns the snapshot it ended on beside its result.
func CheckoutSnapshotForTest(t *Topology, l *lymcwd.Location, branch string) (fabriccore.Snapshot, fabriclayout.CheckoutResult, error) {
	rec := NewMutations(l.HubPath)
	snapshot, err := t.runCheckout(rec, l, branch)
	var result fabriclayout.CheckoutResult
	if err == nil {
		result = fabriclayout.CheckoutResult{Branch: branch, RecordsWorktree: RecordsWorktree(l)}
	}
	result.Mutations = rec.Snapshot()
	return snapshot, result, err
}

// CloneSnapshotForTest clones as CloneHub does and returns the snapshot the flow ended on beside its result.
func CloneSnapshotForTest(cwd string, opts fabriclayout.CloneOptions) (fabriccore.Snapshot, CloneResult, error) {
	return runClone(cwd, opts)
}

// ReadParentTipsSnapshotForTest reads the tips of f's checked-out code branch and returns the snapshot the read ended on.
func ReadParentTipsSnapshotForTest(f *Fabric, fetch bool) (fabriccore.Snapshot, error) {
	branch, err := f.code.CurrentBranch()
	if err != nil {
		return fabriccore.Snapshot{}, err
	}
	return f.runParentTips(branch, fetch)
}

// ReconcileSnapshotForTest runs the reconcile sweep as Reconcile does, with no workspace regeneration.
// It returns the snapshot the flow ended on beside the result.
func ReconcileSnapshotForTest(t *Topology, l *lymcwd.Location) (fabriccore.Snapshot, fabriclayout.ReconcileResult, error) {
	rec := NewMutations(l.HubPath)
	snapshot, result, err := t.runReconcile(rec, l)
	result.Mutations = rec.Snapshot()
	return snapshot, result, err
}

// SetGCAutoThresholdForTest sets the loose-object estimate above which t's removal gc packs a store.
// It sets the threshold on the one Topology, so parallel tests inject per instance.
func SetGCAutoThresholdForTest(t *Topology, threshold int) {
	t.gcAutoThreshold = threshold
}

// GCAutoThresholdForTest returns the loose-object estimate above which t's removal gc packs a store.
func GCAutoThresholdForTest(t *Topology) int {
	return t.gcAutoThreshold
}

// SetScratchBeforeLinkHookForTest sets scratchBeforeLinkHook until the test ends.
// It changes process-global state, so the calling test must not be parallel.
func SetScratchBeforeLinkHookForTest(t *testing.T, hook func()) {
	t.Helper()

	scratchBeforeLinkHook = hook
	t.Cleanup(func() { scratchBeforeLinkHook = nil })
}

// SetSeedPushHookForTest sets seedPushHook until the test ends.
// The hook receives the origin ref about to be pushed, so a test can move origin before either seed push.
// It changes process-global state, so the calling test must not be parallel.
func SetSeedPushHookForTest(t *testing.T, hook func(ref string)) {
	t.Helper()
	seedPushHook = hook
	t.Cleanup(func() { seedPushHook = nil })
}

// SetAnchorFailHookForTest makes every anchor change t begins afterwards call hook around its weft commit or branch move.
// hook is called with afterCommit false before the step and true after it.
// An error it returns fails the change there.
// A nil hook restores production.
// It sets the hook on the one Topology, so parallel tests inject per instance.
func SetAnchorFailHookForTest(t *Topology, hook func(afterCommit bool) error) {
	t.anchor.fail = hook
}

// SetAnchorWeftLockFailForTest replaces the taking of the weft write lock with a call of fail.
// It applies to every anchor change t begins afterwards.
// An error it returns is the failure to take the lock, and a nil fail restores production.
// It sets the hook on the one Topology, so parallel tests inject per instance.
func SetAnchorWeftLockFailForTest(t *Topology, fail func() error) {
	t.anchor.weftLockFail = fail
}

// AnchorApplySnapshotForTest returns the snapshot the run of c's records steps ended on.
func AnchorApplySnapshotForTest(c *AnchorChange) fabriccore.Snapshot {
	return c.applySnapshot
}

// SetWeftHeadSHAForTest makes every anchor change t begins afterwards read the weft's commit after its move through fn.
// It sets the lookup on the one Topology, so parallel tests inject per instance.
func SetWeftHeadSHAForTest(t *Topology, fn func(weftPath string) (string, error)) {
	t.anchor.weftHead = fn
}

// SetScratchPathTrackedForTest replaces the scratch-path tracking check with fn until the test ends.
// It changes process-global state, so the calling test must not be parallel.
func SetScratchPathTrackedForTest(t *testing.T, fn func(worktreeDir, relPath string) (bool, error)) {
	t.Helper()

	scratchPathTracked = fn
	t.Cleanup(func() { scratchPathTracked = PathTracked })
}

// RunStatusFileForTest returns the path of slug's status record at prime, as the installed run-records seam names it.
func RunStatusFileForTest(prime *lymcwd.Location, slug string) string {
	return installedRunRecordPaths.Load().StatusFile(prime, slug)
}

// ReadSnapshotForTest reads one phase of a fresh snapshot with a reader over hub and stores.
func ReadSnapshotForTest(hub string, stores map[fabriccore.Store]string, phase fabriccore.Phase, fields []fabriccore.Field) (fabriccore.Snapshot, error) {
	var snapshot fabriccore.Snapshot
	err := snapshotReader{hub: hub, stores: stores}.read(phase, fields, &snapshot)
	return snapshot, err
}

// WritePendingTeardownForTest writes record as a pending teardown of hub; its way forward is not written.
func WritePendingTeardownForTest(hub string, record fabriclayout.PendingTeardown) error {
	job := fabriccore.TeardownJob{
		Kind: fabriccore.TeardownKind(record.Kind), Slug: record.Slug, Worktree: record.Worktree,
		WeftTip: record.WeftTip, TaskTip: record.TaskTip, Rerun: record.Rerun,
	}
	return writePendingTeardown(hub, job, record.HandedAt)
}

// WarpForTest returns the warp-side gitrepo.Repo of f.
// It gives tests in package fabricengine_test direct access to that repository.
func WarpForTest(f *Fabric) *gitrepo.Repo {
	return f.code
}

// WeftForTest returns the weft-side gitrepo.Repo of f.
// It gives tests in package fabricengine_test direct access to that repository.
func WeftForTest(f *Fabric) *gitrepo.Repo {
	return f.records
}

// WarpProbeDirPrefixForTest is the prefix of the warp probe's throwaway-clone directory names.
// It lets tests in package fabricengine_test assert on those names without repeating the literal.
const WarpProbeDirPrefixForTest = warpProbeDirPrefix

// ExcludePatternForTest builds the anchored .git/info/exclude pattern for an anchor path and a name.
// It lets tests in package fabricengine_test assert on that pattern without repeating its spelling.
var ExcludePatternForTest = fabriccore.ExcludePattern

// IntegrateWeftForTest runs the integration of the weft at weftPath.
// It records into a fresh recorder for the directory that holds weftPath.
// Tests in package fabricengine_test call it to drive the integration directly.
func IntegrateWeftForTest(weftPath, upstream, target string, names []string, fallback string) (IntegrateOutcome, error) {
	return integrateWeft(NewMutations(filepath.Dir(weftPath)), weftPath, upstream, target, names, fallback)
}

// MoveLockPathForTest returns the path of the move lock for the weft at weftPath.
// It lets tests in package fabricengine_test hold that lock.
var MoveLockPathForTest = moveLockPath

// MatchParentBranchForTest finds the worktree path for a parent branch among a list of worktree entries.
// It lets tests in package fabricengine_test drive the match with hand-built WorktreeEntry slices.
// Such tests need no hubforge fixture.
var MatchParentBranchForTest = matchParentBranch

// RemoveWarpWorktreeDirForTest removes a warp worktree directory directly against an arbitrary target.
// Integration tests in package fabricengine_test use it to drive the gate's registered-linked-worktree ownership kind.
// The public remove path refuses an untracked warp worktree at its own dirty check.
// A test that goes through that path never reaches the fallback that runs when git refuses.
// It passes a zero leftoverSeam, which is the production behavior.
func RemoveWarpWorktreeDirForTest(rec *Mutations, l *lymcwd.Location, target string, force bool) error {
	return removeWarpWorktreeDir(rec, l, target, force, leftoverSeam{})
}

// TeardownHubForTest tears down the hub at hubPath, for integration tests in package fabricengine_test.
// A full clone always derives the hub path as a child of its working directory.
// It can therefore never produce a hub outside the operator-named parent.
// It creates hubPath itself to mint the token that teardown requires, so hubPath must not already exist.
// If seed is non-nil, it runs seed on the new directory before the teardown.
// It records into a throwaway recorder, since its callers assert nothing about the record.
func TeardownHubForTest(cwd, hubPath string, seed func(hubPath string) error, cause error) error {
	rec := NewMutations("")
	tok, err := createExclusiveDir(rec, hubPath)
	if err != nil {
		return err
	}
	if seed != nil {
		if err := seed(hubPath); err != nil {
			return err
		}
	}
	return teardownHub(rec, cwd, hubPath, tok, cause)
}

// LooksLikeHubForTest reports whether hubPath looks like a fabric hub.
// It lets integration tests in package fabricengine_test cover the gate's fabric-hub ownership kind.
var LooksLikeHubForTest = looksLikeHub

// IsWarpCheckoutForTest reports whether target is a worktree of repoDir.
// It lets integration tests in package fabricengine_test cover the gate's warp-checkout ownership kind.
// The public reset entry point always passes the same path for both arguments.
// This seam is therefore needed to test a pair that differs.
var IsWarpCheckoutForTest = isAnyWorktreeOf

// IsRegisteredLinkedWorktreeInForTest exposes isRegisteredLinkedWorktreeIn for package fabricengine_test tests.
// It serves integration tests of the gate's registered-linked-worktree ownership kind.
// The check runs against an arbitrary (repoDir, target) pair.
var IsRegisteredLinkedWorktreeInForTest = isRegisteredLinkedWorktreeIn

// DeleteBranchForTest deletes branch in repoDir, subject to the branch-ownership gate.
// Integration tests in package fabricengine_test call it directly.
// The application-level orphan and liveness filter never reaches the gate for the primary weft branch.
// It never reaches the gate for a branch checked out at a worktree either.
// It records into a throwaway `NewMutations("")` recorder, since its callers assert nothing about the record.
func DeleteBranchForTest(l *lymcwd.Location, repoDir, branch string, force bool) error {
	req := branchRequest{
		what:      "test delete branch",
		repoDir:   repoDir,
		branch:    branch,
		ownership: ownedManagedBranch(l),
		dirtiness: dirtyCheckedOutBranch(),
		force:     force,
	}
	return deleteBranch(NewMutations(""), req)
}

// DeleteArchivedWeftBranchForTest runs the remote-branch deletion for an archived weft branch.
// It uses pair-weft ownership and archived-on-remote dirtiness, and returns the recorded mutations.
// Package fabricengine_test integration tests use it, since they cannot build a remoteBranchRequest themselves.
func DeleteArchivedWeftBranchForTest(l *lymcwd.Location, repoDir, warpBranch, branch, archiveTag, leaseSHA string) (fabriclayout.Mutations, error) {
	req := remoteBranchRequest{
		what:      "test delete archived weft branch",
		repoDir:   repoDir,
		remote:    originRemoteName,
		branch:    branch,
		ownership: ownedPairWeftBranch(l, warpBranch),
		dirtiness: dirtyArchivedOnRemote(archiveTag),
		leaseSHA:  leaseSHA,
	}
	rec := NewMutations("")
	_, err := deleteRemoteBranch(rec, req)
	return rec.Snapshot(), err
}

// DeleteArchivedTaskBranchForTest runs the archived task-branch deletion and reports which copies it deleted.
// Package fabricengine_test tests pass a tag or lease that the discard's own archive step never produces.
func DeleteArchivedTaskBranchForTest(repoDir, warpBranch, localTag, originTag, leaseTip string) (localDeleted, originDeleted bool, err error) {
	return deleteArchivedTaskBranch(NewMutations(""), repoDir, warpBranch, localTag, originTag, leaseTip)
}

// DeleteRemoteWithArchivedTipForTest runs the remote-branch deletion for a pair-warp branch.
// The dirtiness is a local-only archived tip, which the remote gate must refuse.
func DeleteRemoteWithArchivedTipForTest(repoDir, warpBranch, archiveTag, leaseSHA string) error {
	_, err := deleteRemoteBranch(NewMutations(""), remoteBranchRequest{
		what:      "test delete remote branch under a local dirtiness kind",
		repoDir:   repoDir,
		remote:    originRemoteName,
		branch:    warpBranch,
		ownership: ownedPairWarpBranch(warpBranch, ""),
		dirtiness: dirtyArchivedTip(archiveTag),
		leaseSHA:  leaseSHA,
	})
	return err
}

// UpdateRemoteBranchWithLeaseForTest updates the remote branch for f's pair warp checkout.
// It takes a caller-chosen lease SHA and returns the recorded mutations.
// Package fabricengine_test tests use it to present a lease that is stale against origin.
// `ResetPairCode` fetches and updates with no window between them, so a stale lease cannot arise there.
func UpdateRemoteBranchWithLeaseForTest(f *Fabric, sha, parentBranch, leaseSHA string) (fabriclayout.Mutations, error) {
	branch, err := f.code.CurrentBranch()
	if err != nil {
		return fabriclayout.Mutations{}, err
	}
	rec := NewMutations("")
	err = updateRemoteBranch(rec, remoteBranchUpdateRequest{
		pathReq: pathRequest{
			what:      "test update remote task branch",
			container: filepath.Dir(f.warpPath),
			target:    f.warpPath,
			ownership: ownedPairWarpCheckout(f.warpPath, f.weftPath, parentBranch),
			dirtiness: dirtyTrackedExcept(nil),
			force:     false,
		},
		repo:         f.code,
		remote:       originRemoteName,
		branch:       branch,
		parentBranch: parentBranch,
		sha:          sha,
		leaseSHA:     leaseSHA,
	})
	return rec.Snapshot(), err
}

// The entries below expose unexported identifiers to package fabricengine_test.
// Some alias production identifiers; others alias fixture helpers whose bodies this file defines.

// NewFabricForTest re-exports newFabric to tests outside package fabricengine.
// newFabric fails the test on error rather than returning it, so callers always get a valid pair.
var NewFabricForTest = newFabric

// newFabric wraps newPaired and fails the test on error instead of returning it; callers expect a valid pair.
func newFabric(t *testing.T, warpPath, weftPath string) *Fabric {
	t.Helper()

	f, err := newPaired(warpPath, weftPath)
	if err != nil {
		t.Fatalf("newPaired(%q, %q) error = %v", warpPath, weftPath, err)
	}
	return f
}

// SeedFabricConfigForTest re-exports seedFabricConfig to tests outside package fabricengine.
var SeedFabricConfigForTest = seedFabricConfig

// seedFabricConfig writes the repo-wide fabric config that Fabric.Commit's classifier reads.
// The classifier reads it from the `weft:main` base at BoardDir(hub).
// warpPath is a plain git checkout in a temporary directory, so its parent directory stands in for the hub.
// The Bolt checkout is not itself a git repository, so the file is written directly without a git add or commit step.
func seedFabricConfig(t *testing.T, warpPath string) {
	t.Helper()

	boardDir := fabriclayout.BoardDir(filepath.Dir(warpPath))
	if err := os.MkdirAll(configengine.ConfigDir(boardDir), 0o755); err != nil {
		t.Fatalf("mkdir repo-wide config dir: %v", err)
	}
	configPath := configengine.ConfigFile(boardDir, "fabric")
	if err := os.WriteFile(configPath, []byte("branch_prefix: \"\"\npathspec: _lym _extra\n"), 0o644); err != nil {
		t.Fatalf("write repo-wide fabric config: %v", err)
	}
}

// WriteWarpFileForTest re-exports writeWarpFile to tests outside package fabricengine.
var WriteWarpFileForTest = writeWarpFile

// writeWarpFile overwrites name in the warp repo at warpPath without staging or committing it.
// Tests use it to dirty a warp-side file before calling Fabric.Commit.
func writeWarpFile(t *testing.T, warpPath, name, content string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(warpPath, name), []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

// pushCall records the arguments of one spawnDetachedPushFn invocation.
// Its fields are exported so that a test in another package can read recorded calls.
type pushCall struct {
	WarpPath     string
	WeftPath     string
	PauseSlug    string
	TeardownSlug string
	ParentLocked bool
	WorkDir      string
}

// pushRecorder collects spawnDetachedPushFn invocations under a mutex.
//
// Fabric.Commit fires the push seam after releasing the commit lock.
// Concurrent Commit calls therefore reach the recorder from several goroutines at once.
// An unguarded append to calls would be a data race that fails the package under -race.
type pushRecorder struct {
	mu    sync.Mutex
	calls []pushCall
	// Err is returned for each recorded push, nil unless a test sets it.
	Err error
}

// record appends req to the recorded calls and returns Err.
func (r *pushRecorder) record(req fabriclayout.PushSpawn) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, pushCall{
		WarpPath:     req.WarpPath,
		WeftPath:     req.WeftPath,
		PauseSlug:    req.PauseSlug,
		TeardownSlug: req.TeardownSlug,
		ParentLocked: req.ParentLocked,
		WorkDir:      req.WorkDir,
	})
	return r.Err
}

// pushRecorders maps each fixture root a test registered to that test's recorder.
var (
	pushRecordersMu sync.Mutex
	pushRecorders   = map[string]*pushRecorder{}
)

// init routes the push seam through recordOrSpawnPush for the whole test binary,
// so a test records the pushes of its own fixture while other tests run beside it.
func init() {
	spawnDetachedPushFn = recordOrSpawnPush
}

// recordOrSpawnPush records req with the recorder whose root holds its records or code path.
// A request no recorder covers is spawned as in production.
func recordOrSpawnPush(req fabriclayout.PushSpawn) error {
	if recorder := pushRecorderFor(req); recorder != nil {
		return recorder.record(req)
	}
	return SpawnDetachedPush(req)
}

// pushRecorderFor returns the recorder whose root holds req's records or code path, or nil when none does.
func pushRecorderFor(req fabriclayout.PushSpawn) *pushRecorder {
	pushRecordersMu.Lock()
	defer pushRecordersMu.Unlock()

	for root, recorder := range pushRecorders {
		for _, path := range []string{req.WeftPath, req.WarpPath} {
			if path == "" {
				continue
			}
			rel, err := filepath.Rel(root, path)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return recorder
			}
		}
	}
	return nil
}

// Reset forgets everything recorded so far.
func (r *pushRecorder) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = nil
}

// Calls returns a copy of the recorded invocations, safe to call while other goroutines still record.
func (r *pushRecorder) Calls() []pushCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]pushCall(nil), r.calls...)
}

// PushSpawnCommandForTest returns the command line the detached push child of a recorded call would run.
func PushSpawnCommandForTest(call pushCall) []string {
	args, _, _ := pushSpawnCommand(fabriclayout.PushSpawn{WarpPath: call.WarpPath, WeftPath: call.WeftPath, WorkDir: call.WorkDir})
	return args
}

// RegisterPushRecorderForTest re-exports registerPushRecorder to tests outside package fabricengine.
var RegisterPushRecorderForTest = registerPushRecorder

// registerPushRecorder returns a recorder that captures, instead of spawning, each push of a worktree under root.
// root is a directory the test owns, such as its hub's path, so tests that each pass their own root run in parallel.
// The recorder covers root under its link-resolved spelling too, and is dropped on cleanup.
func registerPushRecorder(t *testing.T, root string) *pushRecorder {
	t.Helper()

	recorder := &pushRecorder{}
	roots := []string{root}
	if resolved, err := filepath.EvalSymlinks(root); err == nil && resolved != root {
		roots = append(roots, resolved)
	}
	pushRecordersMu.Lock()
	defer pushRecordersMu.Unlock()
	for _, root := range roots {
		pushRecorders[root] = recorder
	}
	t.Cleanup(func() {
		pushRecordersMu.Lock()
		defer pushRecordersMu.Unlock()
		for _, root := range roots {
			delete(pushRecorders, root)
		}
	})
	return recorder
}

// TreeAnchorForTest exposes treeAnchor, the rule that derives the anchor of a branch recording none.
// A table test pins that rule through it.
var TreeAnchorForTest = treeAnchor

// ShowFileForTest exposes showFile, the read of a file's bytes at a revision.
var ShowFileForTest = showFile

// WriteWeftConfigContentForTest exposes writeWeftConfigContent to tests outside the package.
var WriteWeftConfigContentForTest = writeWeftConfigContent

// writeWeftConfigContent overwrites the tracked _lym/config.yaml in weftPath without staging or committing.
// It leaves the weft worktree dirty in its pathspec-covered content, the state a commit test starts from.
func writeWeftConfigContent(t *testing.T, weftPath, content string) {
	t.Helper()

	configPath := filepath.Join(weftPath, "_lym", "config.yaml")
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

// WeftGitDirForTest returns the per-worktree git directory that the correspondence index is scoped to.
// It exposes f.weftGitDir so tests can assert on that directory directly.
func WeftGitDirForTest(f *Fabric) (string, error) {
	return f.weftGitDir()
}

// CorrIndexPathForTest returns the path of the correspondence index.
// Tests use it to load the index directly, without going through a Fabric method.
func CorrIndexPathForTest(f *Fabric) (string, error) {
	return f.corrIndexPath()
}

// CommitWeftForTest stages the pathspec in f's weft and commits it while holding the weft write lock.
// Tests call it to reach the weft-only commit path directly;
// the classify-and-dispatch step in front of it never reaches it in isolation.
// Returns ("", false, nil) when opts.SkipGit is true.
// Snapshot tags force an empty commit when nothing is staged, so the tags are still recorded.
func CommitWeftForTest(f *Fabric, pathspec []string, message string, opts SyncOptions, snapshotTags ...string) (sha string, committed bool, err error) {
	return commitWeftOnlyForTest(f, pathspec, message, snapshotTags, nil, opts)
}

// CommitWeftWithTrailersForTest stages the pathspec in f's weft and commits it with trailers.
// It holds the weft write lock.
// Tests call it to reach the weft commit's trailer handling without the warp-side classification in front of it.
func CommitWeftWithTrailersForTest(f *Fabric, pathspec []string, message string, trailers []fabriclayout.Trailer, opts SyncOptions) (sha string, committed bool, err error) {
	return commitWeftOnlyForTest(f, pathspec, message, nil, trailers, opts)
}

// commitWeftOnlyForTest makes the weft side of a commit under the weft write lock.
// It composes the message and records the correspondence as the commit flow does.
func commitWeftOnlyForTest(f *Fabric, pathspec []string, message string, tags []string, trailers []fabriclayout.Trailer, opts SyncOptions) (sha string, committed bool, err error) {
	if opts.SkipGit {
		return "", false, nil
	}

	lockDir, err := f.ensureWeftLockDir()
	if err != nil {
		return "", false, err
	}
	l, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	defer func() { _ = l.Release() }()

	warpSHA, unborn, err := f.warpHeadSHA()
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: warp CurrentSHA: %w", err)
	}
	composed, allowEmpty, err := fabriccore.CommitWeftMessage(message, warpSHA, unborn, tags, trailers)
	if err != nil {
		return "", false, err
	}
	sha, committed, err = f.commitWeftLocked(pathspec, composed, allowEmpty)
	if err != nil || !committed || unborn {
		return sha, committed, err
	}
	return sha, true, f.RecordCorrespondence(warpSHA, sha)
}

// CommitSnapshotForTest runs the flow of a commit as Commit does and returns the snapshot it ended on.
// It records no mutation and spawns no push.
func CommitSnapshotForTest(f *Fabric, files []string, msg string, tags []string, opts SyncOptions) (fabriccore.Snapshot, error) {
	_, snapshot, err := f.runCommit(files, msg, tags, nil, opts)
	return snapshot, err
}

// SnapshotWarpSHAForTest returns the warp SHA recorded under tag by the newest weft commit on f's current branch.
// Such a commit carries a "Snapshot: <tag>" trailer, and the newest is the newest in topological order.
// A tag never recorded returns "" and a nil error, since an absent tag is normal on a first run.
// Tag matching is byte-exact.
// A dangling Warp-SHA is returned as recorded with a nil error, and the caller validates it at use.
// Tests use it to check that the newest tagged commit wins, along with tag isolation and staleness.
func SnapshotWarpSHAForTest(f *Fabric, tag string) (string, error) {
	commits, err := f.scanWarpSHATrailers()
	if err != nil {
		return "", err
	}

	for _, c := range commits {
		for _, t := range c.snapshotTags {
			if t == tag {
				return c.warpSHA, nil
			}
		}
	}
	return "", nil
}

// WarpPathForTest returns the path of the warp worktree itself, not a repository handle.
// It exposes f's warpPath field so tests can assert against that path directly.
func WarpPathForTest(f *Fabric) string {
	return f.warpPath
}

// WeftLockDirNameForTest is the name of the lock directory that git excludes.
// Tests use it to assert that Status never reports that directory.
const WeftLockDirNameForTest = fabriclayout.RecordsLockDirName

// LoadCorrIndexForTest exposes loadCorrIndex, which loads the correspondence index.
// Tests use it to load the index directly, without going through a Fabric method.
var LoadCorrIndexForTest = loadCorrIndex

// CorrIndexEntriesForTest exposes `ix.entries` to tests.
// It lets a test compare an incrementally built index with one rebuilt by RebuildIndex.
// The result is a []corrEntry. Its element type stays unexported.
// Tests use it through type inference, since corrEntry's fields are exported.
func CorrIndexEntriesForTest(ix *corrIndex) []corrEntry {
	return ix.entries()
}

// CorrIndexExactForTest exposes `ix.exact` to tests.
// It lets a test assert on the correspondence entry recorded for a warp SHA.
func CorrIndexExactForTest(ix *corrIndex, warpSHA string) (corrEntry, bool) {
	return ix.exact(warpSHA)
}

// PathspecNamesForTest exposes `pathspecNames` to tests.
// It lets a test assert on the real, resolved default routing set.
var PathspecNamesForTest = pathspecNames

// PartialCommitErrorWeftCommittedForTest reports whether the weft commit landed.
// It reads the private `weftCommitted` field of `e`.
// Tests use it to tell a landed but unrecorded commit from one that failed entirely.
// The field is outside PartialCommitError's public contract, which covers only the rendered Error() message.
func PartialCommitErrorWeftCommittedForTest(e *PartialCommitError) bool {
	return e.weftCommitted
}

// HookSentinelForTest exposes `hookSentinel` to tests.
// It lets a test assert on the fabric-managed hook marker.
const HookSentinelForTest = hookSentinel

// WarpLayoutForForTest exposes `warpLayoutFor` to tests.
// It lets a test compare the spawn-free hub-sibling fast path with the fallback.
// The fallback calls `lymcwd.ResolveWorktree`, which spawns a process.
var WarpLayoutForForTest = warpLayoutFor

// MergeStateForTest mirrors the fields of `fabriccore.MergeRecord`.
// Tests round-trip this mirror through the on-disk record.
type MergeStateForTest struct {
	Verb          string
	Source        string
	Squash        bool
	Message       string
	WarpStart     string
	WeftStart     string
	WarpSource    string
	WeftSource    string
	WarpOutcome   string
	WeftOutcome   string
	WarpCommitted string
	WeftCommitted string
	StartedAt     time.Time
}

// toMergeState converts m into the merge record, so the package can save it.
func (m MergeStateForTest) toMergeState() *fabriccore.MergeRecord {
	return &fabriccore.MergeRecord{
		Verb:          m.Verb,
		Source:        m.Source,
		Squash:        m.Squash,
		Message:       m.Message,
		WarpStart:     m.WarpStart,
		WeftStart:     m.WeftStart,
		WarpSource:    m.WarpSource,
		WeftSource:    m.WeftSource,
		WarpOutcome:   m.WarpOutcome,
		WeftOutcome:   m.WeftOutcome,
		WarpCommitted: m.WarpCommitted,
		WeftCommitted: m.WeftCommitted,
		StartedAt:     m.StartedAt,
	}
}

// fromMergeState converts st into a MergeStateForTest, and reports whether st is non-nil.
func fromMergeState(st *fabriccore.MergeRecord) (MergeStateForTest, bool) {
	if st == nil {
		return MergeStateForTest{}, false
	}
	return MergeStateForTest{
		Verb:          st.Verb,
		Source:        st.Source,
		Squash:        st.Squash,
		Message:       st.Message,
		WarpStart:     st.WarpStart,
		WeftStart:     st.WeftStart,
		WarpSource:    st.WarpSource,
		WeftSource:    st.WeftSource,
		WarpOutcome:   st.WarpOutcome,
		WeftOutcome:   st.WeftOutcome,
		WarpCommitted: st.WarpCommitted,
		WeftCommitted: st.WeftCommitted,
		StartedAt:     st.StartedAt,
	}, true
}

// SaveMergeStateForTest exposes `f.saveMergeState`, taking the MergeStateForTest mirror.
// Callers need not build a `fabriccore.MergeRecord`.
func SaveMergeStateForTest(f *Fabric, st MergeStateForTest) error {
	return f.saveMergeState(st.toMergeState())
}

// LoadMergeStateForTest exposes `f.loadMergeState`, returning the exported MergeStateForTest mirror.
// It returns a found bool in place of a nil-or-populated pointer.
func LoadMergeStateForTest(f *Fabric) (MergeStateForTest, bool, error) {
	st, err := f.loadMergeState()
	if err != nil {
		return MergeStateForTest{}, false, err
	}
	got, found := fromMergeState(st)
	return got, found, nil
}

// DeleteMergeStateForTest exposes `f.deleteMergeState` to tests.
func DeleteMergeStateForTest(f *Fabric) error {
	return f.deleteMergeState()
}

// MergeRecordExistsForTest exposes `f.mergeRecordExists` to tests.
func MergeRecordExistsForTest(f *Fabric) (bool, error) {
	return f.mergeRecordExists()
}

// ForeignMergeStatePresentForTest reports whether `f.readForeignProbes` finds git-level merge state on either side.
func ForeignMergeStatePresentForTest(f *Fabric) (bool, error) {
	probes, err := f.readForeignProbes()
	return probes.Present(), err
}

// MergeStatePathForTest exposes `f.mergeStatePath`.
// It lets a test assert that the merge record lands at `<weft gitdir>/fabric-merge.json`.
func MergeStatePathForTest(f *Fabric) (string, error) {
	return f.mergeStatePath()
}

// ForgetOriginNamespaceForTest drops the cached origin layout of the store at dir, as a new process starts without it.
// A test that rewrites a store's origin config after a verb read it calls it, so the next verb reads the config again.
func ForgetOriginNamespaceForTest(dir string) {
	namespaceAnswers.Delete(filepath.Clean(dir))
}

// RemoteTeardownSnapshotForTest reads job's snapshot from l as the teardown child does and returns it.
// Every action the rule lists succeeds without running, so nothing is changed.
func RemoteTeardownSnapshotForTest(l *lymcwd.Location, job fabriccore.TeardownJob) (fabriccore.Snapshot, error) {
	run := newTeardownRun(NewMutations(l.HubPath), l, job, nil)
	return runRule(fabriccore.TeardownChild, fabriccore.TeardownChild(fabriccore.Snapshot{}), run.read, nil, succeedingRunners(), nil)
}

// succeedingRunners returns a runner for every action kind a teardown rule lists, each succeeding without running,
// so a snapshot read through them changes nothing.
func succeedingRunners() map[fabriccore.ActionKind]actionRunner {
	done := func(fabriccore.Action) error { return nil }
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionCommit: done, fabriccore.ActionPush: done, fabriccore.ActionTag: done, fabriccore.ActionTagPush: done,
		fabriccore.ActionWorktreeRemove: done, fabriccore.ActionRefDelete: done, fabriccore.ActionSeamCall: done,
	}
}

// RunRemoteTeardownForTest runs job's remote steps from l, with no lock taken and no notice or record written.
// It returns the error that stopped them.
func RunRemoteTeardownForTest(l *lymcwd.Location, job fabriccore.TeardownJob) error {
	return runRemoteTeardown(NewMutations(l.HubPath), l, job, nil).err
}

// PushOwedTagsForTest pushes from l the archive tags of job's slug that origin lacks, with no lock taken.
// It returns the error that stopped the pushes.
func PushOwedTagsForTest(l *lymcwd.Location, job fabriccore.TeardownJob) error {
	return pushOwedTagsByRule(NewMutations(l.HubPath), l, job, nil)
}

// RemoveSnapshotForTest reads the snapshot of a removal of slug as the removal does, with no lock taken.
// The snapshot's phases are those of the refusals followed by those of the removal.
func RemoveSnapshotForTest(t *Topology, l *lymcwd.Location, slug string, force, remote bool) (fabriccore.Snapshot, error) {
	run, err := t.refuseRemoval(l, slug, force, remote, false)
	if err != nil {
		return fabriccore.Snapshot{}, err
	}
	refused, err := run.refusals()
	if err != nil {
		return fabriccore.Snapshot{}, err
	}
	snapshot, err := runRule(fabriccore.Removal, fabriccore.Removal(fabriccore.Snapshot{}), run.read, nil, succeedingRunners(), nil)
	snapshot.Phases = append(refused.Phases, snapshot.Phases...)
	return snapshot, err
}

// CleanupSnapshotForTest reads a sweep of the orphan records branches as Cleanup does, with no lock taken.
// The snapshot is that of the last orphan swept.
func CleanupSnapshotForTest(t *Topology, l *lymcwd.Location, apply, remote bool) (snapshot fabriccore.Snapshot, err error) {
	run, err := t.readCleanup(NewMutations(l.HubPath), l, apply, remote)
	if err != nil {
		return snapshot, err
	}
	for _, i := range run.candidates() {
		if snapshot, err = run.sweep(i, succeedingRunners()); err != nil {
			return snapshot, err
		}
	}
	return snapshot, nil
}

// RemoteWarpSnapshotForTest reads a sweep of origin's task branches as CleanupRemoteWarp does, with no lock taken.
// The snapshot is that of the last candidate swept.
func RemoteWarpSnapshotForTest(t *Topology, l *lymcwd.Location, apply bool, openPRHeads map[string]bool) (snapshot fabriccore.Snapshot, err error) {
	run, err := t.readRemoteWarp(NewMutations(l.HubPath), l, apply, openPRHeads)
	if err != nil {
		return snapshot, err
	}
	for _, branch := range run.candidates() {
		if snapshot, err = run.sweep(branch, succeedingRunners()); err != nil {
			return snapshot, err
		}
	}
	return snapshot, nil
}

// PruneSnapshotForTest reads a prune as Prune does.
func PruneSnapshotForTest(t *Topology, l *lymcwd.Location, apply, force bool) (fabriccore.Snapshot, error) {
	worktrees, err := List(l.WorktreePath())
	if err != nil {
		return fabriccore.Snapshot{}, err
	}
	run, err := t.readPrune(NewMutations(l.HubPath), l, worktrees, apply, force)
	if err != nil {
		return fabriccore.Snapshot{}, err
	}
	return run.sweep(succeedingRunners())
}

// SetTeardownChildReadHookForTest sets the hook that runs just before a teardown job's snapshot is read.
// It returns the function that restores the previous hook.
// It changes process-global state, so the calling test must not be parallel.
func SetTeardownChildReadHookForTest(hook func()) (restore func()) {
	previous := teardownChildReadHook
	teardownChildReadHook = hook
	return func() { teardownChildReadHook = previous }
}

// MergeSnapshotForTest merges source as the verb does, MergeIn or Merge.
// It returns the snapshot the flow ended on beside the result.
func MergeSnapshotForTest(f *Fabric, verb, source string, opts fabriclayout.MergeOptions) (fabriccore.Snapshot, fabriclayout.MergeResult, error) {
	return f.runMerge(verb, source, "", opts)
}

// MergeLifecycleSnapshotForTest runs the lifecycle verb as the verb does, with msg and paths as what it was told.
// It returns the snapshot the flow ended on and the mutations the run recorded.
func MergeLifecycleSnapshotForTest(f *Fabric, verb, msg string, paths []string) (fabriccore.Snapshot, fabriclayout.Mutations, error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	snapshot, _, err := f.runLifecycle(rec, verb, msg, paths)
	return snapshot, rec.Snapshot(), err
}

// TakeOverSnapshotForTest takes the run over as TakeOverRun does.
// It returns the snapshot the flow ended on and the snapshot of each landing beside the result.
func TakeOverSnapshotForTest(prime *lymcwd.Location, req TakeOverRequest) (fabriccore.Snapshot, []fabriccore.Snapshot, fabriclayout.TakeOverResult, error) {
	return runTakeOver(prime, req)
}

// PairBranchSnapshotForTest reads slug's task branch locally and then from origin.
// It returns the snapshot the read ended on.
func PairBranchSnapshotForTest(t *Topology, l *lymcwd.Location, slug string) (fabriccore.Snapshot, error) {
	return t.runPairBranch(l, slug, fabriccore.PairBranchOrOrigin)
}

// DiscardSnapshotForTest discards the task branch as DiscardTaskBranch does and returns both halves' snapshots.
// In a test binary the half on origin runs in process.
func DiscardSnapshotForTest(t *Topology, l *lymcwd.Location, slug, rerun string) (local, origin fabriccore.Snapshot, res fabriclayout.DiscardResult, err error) {
	return t.discardTaskBranch(l, slug, rerun)
}

// HandOverSnapshotForTest hands the run over as HandOverTips does and returns the snapshot the flow ended on.
func HandOverSnapshotForTest(prime *lymcwd.Location, req HandOverRequest) (fabriccore.Snapshot, HandOverResult, error) {
	return runHandOver(prime, req)
}

// SetArchiveTagPushHookForTest sets `archiveTagPushHook` to hook and restores nil in t.Cleanup.
// It mutates a package variable, so only a non-parallel test may call it.
func SetArchiveTagPushHookForTest(t testing.TB, hook func(tagRef string) error) {
	t.Helper()

	archiveTagPushHook = hook
	t.Cleanup(func() { archiveTagPushHook = nil })
}

// SetOwedTipPushedHookForTest sets `owedTipPushedHook` to hook and restores nil in t.Cleanup.
// It mutates a package variable, so only a non-parallel test may call it.
func SetOwedTipPushedHookForTest(t testing.TB, hook func()) {
	t.Helper()

	owedTipPushedHook = hook
	t.Cleanup(func() { owedTipPushedHook = nil })
}

// SetTakeoverBeforePushHookForTest sets `takeoverBeforePushHook` to hook and restores nil in t.Cleanup.
// It mutates a package variable, so only a non-parallel test may call it.
func SetTakeoverBeforePushHookForTest(t testing.TB, hook func(attempt int)) {
	t.Helper()

	takeoverBeforePushHook = hook
	t.Cleanup(func() { takeoverBeforePushHook = nil })
}

// SetArchiveSleepForTest replaces the real sleep between t's archive-tag push attempts with sleep.
// The seam sits on each Topology, so parallel tests inject their own sleep per instance.
func SetArchiveSleepForTest(t *Topology, sleep func(time.Duration)) {
	t.archiveSleep = sleep
}

// SetAddBeforeWeftReplaceHookForTest sets addBeforeWeftReplaceHook to fn and restores the previous value in t.Cleanup.
// It mutates a package var, so it is usable only from a non-parallel test.
func SetAddBeforeWeftReplaceHookForTest(t testing.TB, fn func()) {
	t.Helper()

	original := addBeforeWeftReplaceHook
	addBeforeWeftReplaceHook = fn
	t.Cleanup(func() { addBeforeWeftReplaceHook = original })
}

// DeleteTaskBranchAtTipForTest exposes the gated task-branch deletion to package fabricengine_test integration tests.
// They hand it a tip other than the one currently on origin, to prove the lease holds.
// It passes a throwaway NewMutations("") recorder, since its callers assert nothing about the record.
func DeleteTaskBranchAtTipForTest(l *lymcwd.Location, warpBranch, parentBranch, tip string) (deleted bool, keptReason string) {
	deleted, keptReason, _ = deleteTaskBranchAtTip(NewMutations(""), l, warpBranch, parentBranch, tip)
	return deleted, keptReason
}

// CommitPendingRecordsForTest exposes the pending-record commit to package fabricengine_test integration tests.
// They drive a sibling location that Remove would refuse or tear down before the commit is observable on its own.
// It passes a throwaway NewMutations("") recorder, since its callers assert nothing about the record.
func CommitPendingRecordsForTest(l *lymcwd.Location, slug, warpBranch string) (committed bool, err error) {
	return commitPendingRecords(NewMutations(""), l, slug, warpBranch, false)
}

// CleanupRemoteWarpWithHookForTest runs the cleanup and calls afterEnumerate between enumeration and the first deletion,
// so an integration test can move a branch tip after it was observed and prove the lease holds.
func CleanupRemoteWarpWithHookForTest(t *Topology, l *lymcwd.Location, apply bool, openPRHeads map[string]bool, afterEnumerate func()) (fabriclayout.RemoteWarpCleanupResult, error) {
	return t.cleanupRemoteWarp(l, apply, openPRHeads, afterEnumerate)
}

// SetLeftoverSeamForTest makes t's Remove finish a directory git deregistered but left on disk.
// It uses remove in place of the contained removal and sleep in place of a real sleep.
// A nil argument keeps the production behaviour for that part.
// It sets the seam on the one Topology, so parallel tests inject per instance.
func SetLeftoverSeamForTest(t *Topology, remove func(container, target string) (removed, wasDir bool, err error), sleep func(delay time.Duration)) {
	t.leftover.remove = remove
	t.leftover.sleep = sleep
}

// SetLeftoverRefillForTest makes t's Remove call refill with each path that `git worktree remove` exited cleanly on.
// It runs before Remove looks for a directory left on disk, so a test can play a late writer refilling it.
// It sets the seam on the one Topology, so parallel tests inject per instance.
func SetLeftoverRefillForTest(t *Topology, refill func(target string)) {
	t.leftover.refill = refill
}

// SetTeardownWaitForTest shortens how long t's Remove waits for the pair's teardown lock.
// It sets the wait on the one Topology, so parallel tests inject per instance.
func SetTeardownWaitForTest(t *Topology, wait time.Duration) {
	t.teardownWait = wait
}

// SetTeardownChildEndsForTest makes t's teardowns leave their remote half as a detached child that ended early does.
// The job is recorded as a pending teardown and none of its remote steps runs.
// Passing false restores the in-process run.
// It sets the seam on the one Topology, so parallel tests inject per instance.
func SetTeardownChildEndsForTest(t *Topology, ends bool) {
	t.teardownChildEnds = ends
}

// SetCleanupAfterEnumerateForTest makes t's Cleanup call hook once per orphan.
// It calls hook right before the orphan's slug's teardown lock is taken.
// It sets the hook on the one Topology, so parallel tests inject per instance.
func SetCleanupAfterEnumerateForTest(t *Topology, hook func()) {
	t.cleanupAfterEnumerate = hook
}

// SetTeardownHooksForTest sets the two teardown hooks until the test ends and restores nil on cleanup.
// A nil argument leaves that hook unset.
// It changes process-global state, so the calling test must not be parallel.
func SetTeardownHooksForTest(t *testing.T, heldByPush, afterRemoveTeardown func()) {
	t.Helper()

	detachedPushHeldHook = heldByPush
	removeAfterTeardownHook = afterRemoveTeardown
	t.Cleanup(func() {
		detachedPushHeldHook = nil
		removeAfterTeardownHook = nil
	})
}

// SetHousekeepHookForTest sets the hook that runs before a Remove's store housekeeping.
// It returns the function that restores the previous one.
// It changes process-global state, so the calling test must not be parallel.
func SetHousekeepHookForTest(hook func(slug string)) (restore func()) {
	previous := housekeepHook
	housekeepHook = hook
	return func() { housekeepHook = previous }
}

// SetRemoveAfterLockHookForTest sets the hook that runs inside a removal right after it takes the teardown lock.
// An error from the hook fails the removal.
// It returns the function that restores the previous hook.
// It changes process-global state, so the calling test must not be parallel.
func SetRemoveAfterLockHookForTest(hook func() error) (restore func()) {
	previous := removeAfterLockHook
	removeAfterLockHook = hook
	return func() { removeAfterLockHook = previous }
}

// SetRemoveBeforeWeftDeleteHookForTest sets the hook that runs before each leased delete of a weft branch on origin.
// It restores nil in t.Cleanup.
// It mutates a package var, so it is usable only from a non-parallel test.
func SetRemoveBeforeWeftDeleteHookForTest(t testing.TB, hook func()) {
	t.Helper()

	removeBeforeWeftDeleteHook = hook
	t.Cleanup(func() { removeBeforeWeftDeleteHook = nil })
}

// CodeLymLink returns the path to the _lym junction link in a named slug's warp worktree.
// It is the warp-side end of the junction that points into the paired weft worktree.
// Package fabricengine_test tests use it as a setup helper.
func CodeLymLink(l *lymcwd.Location, slug string) string {
	return filepath.Join(l.HubPath, slug, l.AnchorRel, lymdirs.LymDirName)
}

// WireJunctions wires the warp junctions for names in the worktree of slug and records no changes.
// It serves package fabricengine_test tests, which have no recorder to pass.
func WireJunctions(l *lymcwd.Location, slug string, names []string) error {
	return WireJunctionsWith(nil, l, slug, names)
}

// lockWaitWaiters maps a lock path to the channel its test waits on.
var lockWaitWaiters sync.Map

// installLockWaitDispatch installs the lock-wait hook once for the process.
var installLockWaitDispatch sync.Once

// AwaitLockWaitForTest registers lockPath and returns a channel.
// The channel closes when a merge verb, a pull or a replay is about to wait for the lock at that path.
// Only the registered path is signalled, so parallel tests each wait for their own verb.
func AwaitLockWaitForTest(t *testing.T, lockPath string) <-chan struct{} {
	t.Helper()

	installLockWaitDispatch.Do(func() {
		hook := func(path string) {
			if waiter, ok := lockWaitWaiters.LoadAndDelete(path); ok {
				close(waiter.(chan struct{}))
			}
		}
		lockWaitHook.Store(&hook)
	})
	signal := make(chan struct{})
	lockWaitWaiters.Store(lockPath, signal)
	t.Cleanup(func() { lockWaitWaiters.Delete(lockPath) })
	return signal
}

// RegenerateHubWorkspaceWithinForTest regenerates the hub workspace with the lock wait the caller passes.
// A test passes a short wait, so it does not sit out the production wait.
func RegenerateHubWorkspaceWithinForTest(rec *Mutations, l *lymcwd.Location, wait time.Duration) (string, error) {
	return regenerateHubWorkspace(rec, l, wait)
}

// HubWorkspaceFilesForTest returns the files a regeneration at l would hand the workspace builder, building none.
// It reads the layout under the hub workspace lock, waiting long enough that a loaded machine does not give up.
func HubWorkspaceFilesForTest(l *lymcwd.Location) ([]fabriclayout.WorkspaceFile, error) {
	prime, err := PrimeName(l)
	if err != nil {
		return nil, err
	}
	names := pairFolderNames(l.HubPath)
	if pathPresent(fabriclayout.BoltDir(l.HubPath)) {
		release, err := lockHubWorkspace(NewMutations(l.HubPath), l.HubPath, time.Minute)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	layout, err := hubWorkspaceFolders(l, prime, names)
	if err != nil {
		return nil, fmt.Errorf("compute workspace folders: %w", err)
	}
	return hubWorkspaceFiles(l, prime, layout)
}

// SetHubWorkspaceBeforeLockHookForTest sets the hook that runs just before the hub workspace lock is taken.
// The hook is reset to nil when the test ends.
// It changes process-global state, so the calling test must not be parallel.
func SetHubWorkspaceBeforeLockHookForTest(t *testing.T, hook func()) {
	t.Helper()

	hubWorkspaceBeforeLockHook = hook
	t.Cleanup(func() { hubWorkspaceBeforeLockHook = nil })
}

// ReplayWeftForTest replays the weft of worktree against its configured upstream as last fetched.
// The replay records into a throwaway recorder.
func ReplayWeftForTest(l *lymcwd.Location, worktree string, ended map[string]string) (ReplayOutcome, error) {
	upstream, err := gitrepo.New(worktree).UpstreamSHA()
	if err != nil {
		return ReplayOutcome{}, err
	}
	return replayWeft(NewMutations(l.HubPath), l, worktree, upstream, EndedSet(ended))
}

// ReplayBoltForTest replays the Bolt board in boardDir against its configured upstream as last fetched.
// The replay records into a throwaway recorder.
func ReplayBoltForTest(l *lymcwd.Location, boardDir string, ended map[string]string) (ReplayOutcome, error) {
	upstream, err := gitrepo.New(boardDir).UpstreamSHA()
	if err != nil {
		return ReplayOutcome{}, err
	}
	return replayBolt(NewMutations(l.HubPath), l, boardDir, upstream, EndedSet(ended))
}

// ReplaySnapshotForTest replays dir against upstream as the verbs do, into a throwaway recorder.
// It returns the snapshot the flow ended on beside what it did.
func ReplaySnapshotForTest(l *lymcwd.Location, dir, upstream string, ended EndedSet, store fabriccore.Store) (fabriccore.Snapshot, ReplayOutcome, error) {
	return runReplay(NewMutations(l.HubPath), l, dir, upstream, ended, store)
}

// PullSnapshotForTest pulls as Pull does and returns the snapshot the flow ended on beside the result.
func PullSnapshotForTest(f *Fabric, opts SyncOptions) (fabriccore.Snapshot, fabriclayout.PullResult, error) {
	rec := NewMutations(filepath.Dir(f.warpPath))
	snapshot, result, err := f.runPull(rec, opts)
	result.Mutations = rec.Snapshot()
	return snapshot, result, err
}

// BoltPullSnapshotForTest pulls as Pull does and returns the snapshot the flow ended on beside the result.
func BoltPullSnapshotForTest(b *Bolt, opts SyncOptions, rec *Mutations) (fabriccore.Snapshot, fabriclayout.BoltSkip, string, error) {
	if opts.SkipGit {
		return fabriccore.Snapshot{}, "", "", nil
	}
	leaveGate := pauserecord.Admit(pushLockGateOp)
	defer leaveGate()
	fetchErr, err := b.fetchForPull()
	if err != nil {
		return fabriccore.Snapshot{}, "", "", err
	}
	snapshot, writeLock, skip, detail, err := b.runPull(rec, fetchErr)
	if err == nil {
		_ = writeLock.Release()
	}
	return snapshot, skip, detail, err
}

// PullHubSnapshotForTest pulls the hub as PullHub does and returns the snapshot the flow ended on beside the result.
func PullHubSnapshotForTest(prime *lymcwd.Location, opts SyncOptions, lockPair PairLock) (fabriccore.Snapshot, fabriclayout.HubPullResult, error) {
	rec := NewMutations(prime.HubPath)
	snapshot, sides, err := runPullHub(rec, prime, opts, lockPair)
	result := fabriclayout.HubPullResult{Sides: sides}
	result.Mutations = rec.Snapshot()
	return snapshot, result, err
}

// RunDirForTest returns slug's record directory relative to the records repository, as the replay reads it.
func RunDirForTest(l *lymcwd.Location, slug string) string {
	return runDirInRecords(l, slug)
}

// TreeStatusRelForTest returns the path of a run's status record in a records tree, as the installed seam names it.
func TreeStatusRelForTest(runID string) (string, error) {
	return installedRunRecordPaths.Load().TreeStatusRel(runID)
}

// RunsRootRelForTest returns the run-records root, relative to an anchor, as the installed seam names it.
func RunsRootRelForTest() string {
	return installedRunRecordPaths.Load().RunsRootRel()
}

// WithoutBoltReplayersForTest empties the registry of Bolt replayers.
// The returned function restores the set it held.
// It changes process-global state, so the calling test must not be parallel.
func WithoutBoltReplayersForTest() (restore func()) {
	previous := boltReplayerSet.Swap(&[]BoltReplayer{})
	return func() { boltReplayerSet.Store(previous) }
}

// ReadEndedSetForTest reads the ended set for slugs and returns it as a plain map[string]string.
func ReadEndedSetForTest(recordsRoot, boltRef string, slugs []string, localCreated map[string]string) (map[string]string, error) {
	ended, err := readEndedSet(recordsRoot, boltRef, slugs, localCreated)
	return map[string]string(ended), err
}

// RecordsConflictWayForwardForTest is fabriccore.RecordsConflictWayForward.
// That function produces the way-forward line a records conflict names, so a test can assert its exact text.
var RecordsConflictWayForwardForTest = fabriccore.RecordsConflictWayForward

// PushStepForTest names the push that retries f, the push step a way-forward line ends with.
func PushStepForTest(f fabriclayout.FailedPush) string {
	return fabriccore.PushStep(f, verbDirsOf(f.RepoPath, f.CodeWorktree))
}

// RewoundWayForwardForTest is rewoundWayForward.
// That function produces the way-forward line a rewound task branch names, so a test can assert its exact text.
var RewoundWayForwardForTest = rewoundWayForward

// WeftDirtyStopForTest is weftDirtyStop for a Fabric holding only warpPath and weftPath.
func WeftDirtyStopForTest(warpPath, weftPath, branch string, paths []string) *WeftStopError {
	return (&Fabric{warpPath: warpPath, weftPath: weftPath}).weftDirtyStop(branch, paths, errors.New("dirty"))
}

// WeftConflictStopForTest is weftConflictStop for a Fabric holding only warpPath and weftPath.
func WeftConflictStopForTest(warpPath, weftPath, branch string, paths, ahead []string) *WeftStopError {
	return (&Fabric{warpPath: warpPath, weftPath: weftPath}).weftConflictStop(branch, paths, ahead, ErrReplayConflict)
}

// ReconcileJudgeSnapshotForTest judges the scope's branches against origin and returns the snapshot its phases read.
func ReconcileJudgeSnapshotForTest(l *lymcwd.Location, scope fabriclayout.ReconcileScope, opts ReconcileOptions) (fabriccore.Snapshot, error) {
	_, snapshot, err := judgeAgainstOrigin(l, scope, opts)
	return snapshot, err
}

// RecordPushFailureNotifyingForTest exposes recordPushFailure.
// It writes a failed-push record and mails it through the notifier the test passes, never the installed one.
var RecordPushFailureNotifyingForTest = recordPushFailure

// HoldHubPauseForTest installs a Defer gate for slug over a temp pause record that holds one live hub entry.
// The gate stays installed until the test ends.
// It changes process-global state, so the calling test must not be parallel.
func HoldHubPauseForTest(t *testing.T, slug string) {
	t.Helper()

	recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	now := time.Now()
	if _, err := pauserecord.Update(recordPath, now, func(r *pauserecord.Record) error {
		r.Live = []pauserecord.Entry{{Scope: pauserecord.ScopeHub, PausedAt: now}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{
		Geometry: pauserecord.Geometry{RecordPath: recordPath, Slug: slug},
		Defer:    true,
		Notify:   func(string) {},
		Sleep:    func(context.Context, time.Duration) error { return errors.New("the test's pause is never lifted") },
	}))
}

// PauseGateForTest installs a gate over a temp pause record that holds no live entry.
// cover adds one live hub entry.
// Each time the gate sleeps it counts one wait, runs atWait when it is not nil, and then lifts the entry.
// The gate stays installed until the test ends.
// It changes process-global state, so the calling test must not be parallel.
func PauseGateForTest(t *testing.T, atWait func()) (cover func(), waits *int) {
	t.Helper()

	recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	pausedAt := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	setLive := func(live ...pauserecord.Entry) {
		t.Helper()
		if _, err := pauserecord.Update(recordPath, pausedAt, func(r *pauserecord.Record) error {
			r.Live = live
			return nil
		}); err != nil {
			t.Errorf("pauserecord.Update: %v", err)
		}
	}
	setLive()
	waits = new(int)
	t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{
		Geometry: pauserecord.Geometry{RecordPath: recordPath, Slug: "held-pair"},
		Notify:   func(string) {},
		Sleep: func(context.Context, time.Duration) error {
			*waits++
			if atWait != nil {
				atWait()
			}
			setLive()
			return nil
		},
	}))
	return func() { setLive(pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: pausedAt}) }, waits
}

// PassingPauseGateForTest installs a gate over a temp pause record that holds one live hub entry for the whole test.
// Each wait the gate makes counts once and runs atWait, and then the call goes through with the entry still live.
// atWait therefore runs at every point where a call would be held, until a call admits the process.
// The gate stays installed until the test ends.
// It changes process-global state, so the calling test must not be parallel.
func PassingPauseGateForTest(t *testing.T, atWait func()) (waits *int) {
	t.Helper()

	recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	pausedAt := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	if _, err := pauserecord.Update(recordPath, pausedAt, func(r *pauserecord.Record) error {
		r.Live = []pauserecord.Entry{{Scope: pauserecord.ScopeHub, PausedAt: pausedAt}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	waits = new(int)
	t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{
		Geometry: pauserecord.Geometry{RecordPath: recordPath, Slug: "held-pair"},
		Notify:   func(string) {},
		Sleep: func(context.Context, time.Duration) error {
			*waits++
			atWait()
			return errors.New("the test's pause lets the call through")
		},
	}))
	return waits
}

// Lock file names in a records worktree's lock directory.
const (
	WeftPushLockFileForTest  = weftPushLockFile
	WeftWriteLockFileForTest = weftWriteLockFile
)

// LockFreeForTest reports whether another holder could take the lock at path now.
// It creates the lock's directory when it is missing, takes the lock by one try and releases it at once.
func LockFreeForTest(t *testing.T, path string) bool {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Errorf("MkdirAll(%s): %v", filepath.Dir(path), err)
		return false
	}
	held, acquired, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		t.Errorf("TryAcquireWriteLock(%s) error = %v", path, err)
		return false
	}
	if acquired {
		_ = held.Release()
	}
	return acquired
}

// PushWarpRebaseFreeAt runs one classified push of the code side at warpPath, with no records side and no push lock,
// so a test drives the code side's failure classes alone.
func PushWarpRebaseFreeAt(warpPath string, opts SyncOptions) (fabriclayout.PushResult, error) {
	hubPath := filepath.Dir(warpPath)
	return fabriclayout.PushResult{}, pushClassified(NewMutations(hubPath), hubPath, fabriclayout.RepoCode, warpPath, opts, nil)
}

// PushBranch is PushWarpRebaseFreeAt over the code side of f.
func (f *Fabric) PushBranch(opts SyncOptions) (fabriclayout.PushResult, error) {
	return PushWarpRebaseFreeAt(f.warpPath, opts)
}

// SetBeforeWireForTest makes the Add call on t run hook once the new pair's weft worktree exists.
// The hook runs before the pair's junctions are wired.
// It sets the hook on the one Topology, so parallel tests inject per instance.
func SetBeforeWireForTest(t *Topology, hook func()) {
	t.beforeWire = hook
}
